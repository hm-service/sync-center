package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"sync-center/server/core"
)

// blobDir 是两层分片目录：blobs/<sha256[0:2]>/<sha256[2:4]>，避免单目录堆积过多文件。
func (s *Store) blobDir(digest string) string {
	return filepath.Join(s.dir, "blobs", digest[0:2], digest[2:4])
}

func (s *Store) blobPath(digest string) string { return filepath.Join(s.blobDir(digest), digest) }

// HasBlob 报告 blob 是否存在，并返回它的大小。
func (s *Store) HasBlob(digest string) (bool, int64) {
	info, err := os.Stat(s.blobPath(digest))
	if err != nil {
		return false, 0
	}
	return true, info.Size()
}

// missingBlobs 返回清单中内容缺失的摘要，按摘要排序；存在但大小不符视为损坏。
func (s *Store) missingBlobs(files []core.File) ([]string, error) {
	seen := make(map[string]struct{}, len(files))
	missing := make([]string, 0)
	for _, file := range files {
		if _, ok := seen[file.SHA256]; ok {
			continue
		}
		seen[file.SHA256] = struct{}{}
		info, err := os.Stat(s.blobPath(file.SHA256))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				missing = append(missing, file.SHA256)
				continue
			}
			return nil, err
		}
		if info.Size() != file.Size {
			return nil, core.Fail(422, "BLOB_MISMATCH", "app.error.blob_size_mismatch", file.SHA256, info.Size(), file.Size)
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// PutBlob 流式写入并按内容校验哈希；内容已存在时不重复落盘。
// 与同车道提交串行，避免上传与回收交错。
func (s *Store) PutBlob(namespace, deviceID, digest string, body io.Reader, maxBytes int64) (int64, error) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	_, release := s.acquireLane(namespace + "/" + deviceID)
	defer release()
	if exists, _ := s.HasBlob(digest); exists {
		return 0, nil
	}
	tmp, err := os.CreateTemp(filepath.Join(s.dir, "tmp"), "blob-*")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(body, maxBytes+1))
	if err != nil {
		tmp.Close()
		return 0, err
	}
	if written > maxBytes {
		tmp.Close()
		return 0, core.Fail(413, "TOO_LARGE", "app.error.blob_over_limit", maxBytes)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != digest {
		return 0, core.Fail(422, "BLOB_MISMATCH", "app.error.blob_hash_mismatch", actual, digest)
	}
	dir := s.blobDir(digest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	if err := os.Rename(name, s.blobPath(digest)); err != nil {
		return 0, err
	}
	if err := syncDir(dir); err != nil {
		return 0, err
	}
	return written, nil
}

// OpenBlob 打开 blob 供下载；调用方负责关闭。
func (s *Store) OpenBlob(digest string) (*os.File, int64, error) {
	file, err := os.Open(s.blobPath(digest))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, ErrBlobAbsent
		}
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// walkBlobs 遍历分片目录下的全部 blob，回调收到摘要、路径与大小。
func (s *Store) walkBlobs(visit func(digest, path string, size int64) error) error {
	root := filepath.Join(s.dir, "blobs")
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return visit(entry.Name(), path, info.Size())
	})
}

func (s *Store) countBlobs() (int, int64, error) {
	count := 0
	var total int64
	err := s.walkBlobs(func(_ string, _ string, size int64) error {
		count++
		total += size
		return nil
	})
	return count, total, err
}

// Garbage 回收没有被任何存活快照引用的 blob 与过期的临时文件。
// 任何快照读不出来时整体失败，宁可留垃圾也不误删。
func (s *Store) Garbage(grace time.Duration) (int, error) {
	s.mu.Lock()
	if s.gc {
		s.mu.Unlock()
		return 0, core.Fail(423, "GC_RUNNING", "app.error.gc_running")
	}
	s.gc = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.gc = false
		s.mu.Unlock()
	}()

	// 写闸让回收与全部车道写入互斥；宽限期留给「已上传、尚未提交」的 blob。
	s.gate.Lock()
	defer s.gate.Unlock()

	referenced := make(map[string]struct{})
	for _, lane := range s.Lanes() {
		metas, err := s.ListSnapshots(lane.Namespace, lane.DeviceID, 1<<20)
		if err != nil {
			return 0, err
		}
		for _, meta := range metas {
			snapshot, err := s.ReadSnapshot(lane.Namespace, lane.DeviceID, meta.Seq)
			if err != nil {
				var failure *Error
				if errors.As(err, &failure) {
					return 0, failure
				}
				return 0, err
			}
			for _, file := range snapshot.Files {
				referenced[file.SHA256] = struct{}{}
			}
		}
	}

	var stale []string
	if err := s.walkBlobs(func(digest, path string, _ int64) error {
		if _, ok := referenced[digest]; ok {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if time.Since(info.ModTime()) < grace {
			return nil
		}
		stale = append(stale, path)
		return nil
	}); err != nil {
		return 0, err
	}
	removed := 0
	for _, path := range stale {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		removed++
		// 顺手清掉空了的分片目录；非空时 Remove 失败，忽略即可。
		_ = os.Remove(filepath.Dir(path))
		_ = os.Remove(filepath.Dir(filepath.Dir(path)))
	}

	if err := s.sweepTemp(grace); err != nil {
		return removed, err
	}
	return removed, nil
}

// BlobInfo 是 blob 列表的一项。
type BlobInfo struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// ListBlobs 按摘要字典序分页返回 blob。
func (s *Store) ListBlobs(offset, limit int) ([]BlobInfo, int, error) {
	all := make([]BlobInfo, 0, 64)
	if err := s.walkBlobs(func(digest, _ string, size int64) error {
		all = append(all, BlobInfo{SHA256: digest, Size: size})
		return nil
	}); err != nil {
		return nil, 0, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].SHA256 < all[j].SHA256 })
	total := len(all)
	if offset >= total {
		return []BlobInfo{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

// GCRunning 报告是否正在回收。
func (s *Store) GCRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gc
}

func (s *Store) sweepTemp(grace time.Duration) error {
	entries, err := os.ReadDir(filepath.Join(s.dir, "tmp"))
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-grace)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, "tmp", entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove temp %s: %w", entry.Name(), err)
		}
	}
	return nil
}
