package app

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"

	"sync-center/server/core"
)

var (
	snapshotName = regexp.MustCompile(`^(\d{8})\.jsonl$`)
	tagPattern   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// Meta 是快照首行，也是列表接口返回的形态。
type Meta = core.Meta

// Snapshot 是完整快照。
type Snapshot struct {
	Meta
	Files []core.File
}

func (s *Store) snapshotDir(namespace, deviceID string) string {
	return filepath.Join(s.dir, "namespaces", namespace, deviceID)
}

func (s *Store) snapshotPath(namespace, deviceID string, seq uint64) string {
	return filepath.Join(s.snapshotDir(namespace, deviceID), fmt.Sprintf("%08d.jsonl", seq))
}

// writeSnapshot 写临时文件再原子改名，两次 fsync 保证目录项落盘。
// tagSeqs 返回被标签钉住的快照号，裁剪时保留。
func (s *Store) tagSeqs(namespace, deviceID string) (map[uint64]bool, error) {
	tags, err := s.db.Tags(namespace, deviceID)
	if err != nil {
		return nil, err
	}
	pinned := make(map[uint64]bool, len(tags))
	for _, seq := range tags {
		pinned[seq] = true
	}
	return pinned, nil
}

func (s *Store) writeSnapshot(namespace, deviceID string, meta Meta, files []core.File) error {
	dir := s.snapshotDir(namespace, deviceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(s.dir, "tmp"), "snap-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	writer := bufio.NewWriterSize(tmp, 64<<10)
	if err := writeLine(writer, meta); err != nil {
		tmp.Close()
		return err
	}
	for _, file := range core.Sorted(files) {
		if err := writeLine(writer, file); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := writer.Flush(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, s.snapshotPath(namespace, deviceID, meta.Seq)); err != nil {
		return err
	}
	if err := syncDir(filepath.Join(s.dir, "tmp")); err != nil {
		return err
	}
	return syncDir(dir)
}

func writeLine(writer io.Writer, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := writer.Write(raw); err != nil {
		return err
	}
	_, err = writer.Write([]byte{'\n'})
	return err
}

// ReadSnapshot 读取完整快照，首行的 seq 必须与文件名一致。
func (s *Store) ReadSnapshot(namespace, deviceID string, seq uint64) (Snapshot, error) {
	file, err := os.Open(s.snapshotPath(namespace, deviceID, seq))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Snapshot{}, ErrSnapshotAbsent
		}
		return Snapshot{}, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64<<10)
	first, err := reader.ReadBytes('\n')
	if err != nil {
		return Snapshot{}, damaged(namespace, deviceID, seq)
	}
	var meta Meta
	if err := json.Unmarshal(first, &meta); err != nil {
		return Snapshot{}, damaged(namespace, deviceID, seq)
	}
	if meta.Seq != seq {
		return Snapshot{}, damaged(namespace, deviceID, seq)
	}
	var files []core.File
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var file core.File
			if err := json.Unmarshal(line, &file); err != nil {
				return Snapshot{}, damaged(namespace, deviceID, seq)
			}
			files = append(files, file)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Snapshot{}, damaged(namespace, deviceID, seq)
		}
	}
	meta.FileCount = len(files)
	return Snapshot{Meta: meta, Files: files}, nil
}

func damaged(namespace, deviceID string, seq uint64) error {
	return core.Fail(409, "DAMAGED_SNAPSHOT", "app.error.snapshot_damaged", namespace, deviceID, seq)
}

// ListSnapshots 按 seq 倒序返回元数据，最多 limit 条。
func (s *Store) ListSnapshots(namespace, deviceID string, limit int) ([]Meta, error) {
	entries, err := os.ReadDir(s.snapshotDir(namespace, deviceID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Meta{}, nil
		}
		return nil, err
	}
	sequences := make([]uint64, 0, len(entries))
	for _, entry := range entries {
		match := snapshotName.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		value, err := strconv.ParseUint(match[1], 10, 64)
		if err != nil {
			continue
		}
		sequences = append(sequences, value)
	}
	sort.Slice(sequences, func(i, j int) bool { return sequences[i] > sequences[j] })
	if limit > 0 && len(sequences) > limit {
		sequences = sequences[:limit]
	}
	metas := make([]Meta, 0, len(sequences))
	for _, seq := range sequences {
		meta, err := s.readMeta(namespace, deviceID, seq)
		if err != nil {
			return nil, err
		}
		metas = append(metas, meta)
	}
	return metas, nil
}

func (s *Store) readMeta(namespace, deviceID string, seq uint64) (Meta, error) {
	file, err := os.Open(s.snapshotPath(namespace, deviceID, seq))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Meta{}, ErrSnapshotAbsent
		}
		return Meta{}, err
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 4096)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return Meta{}, damaged(namespace, deviceID, seq)
	}
	var meta Meta
	if err := json.Unmarshal(line, &meta); err != nil {
		return Meta{}, damaged(namespace, deviceID, seq)
	}
	if meta.Seq != seq {
		return Meta{}, damaged(namespace, deviceID, seq)
	}
	// fileCount 写在首行里，列表接口不必把整个 manifest 读一遍
	return meta, nil
}

func sameFiles(left, right []core.File) bool {
	if len(left) != len(right) {
		return false
	}
	a, b := core.Sorted(left), core.Sorted(right)
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func totalBytes(files []core.File) int64 {
	var total int64
	for _, file := range files {
		total += file.Size
	}
	return total
}

// pruneLocked 按保留数裁掉最旧的快照，标签指向的保留。调用方持有 s.mu。
func (s *Store) pruneLocked(namespace, deviceID string, keep int, pinned map[uint64]bool) error {
	if keep <= 0 {
		return nil
	}
	metas, err := s.ListSnapshots(namespace, deviceID, 1<<20)
	if err != nil {
		return err
	}
	if len(metas) <= keep {
		return nil
	}
	for _, meta := range metas[keep:] {
		if pinned[meta.Seq] {
			continue
		}
		if err := os.Remove(s.snapshotPath(namespace, deviceID, meta.Seq)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
