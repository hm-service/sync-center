// Package app 实现数据目录上的设备绑定、快照、标签与 blob。
// 快照是不可变文件；设备绑定与标签存 SQLite，head 由快照目录推导。
package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"sync-center/server/core"
	"sync-center/server/db"
)

// Error 与常见错误是对 core 的别名，api 层仍以 app.Error 引用。
type Error = core.Error

var (
	ErrLaneUnknown    = core.ErrLaneUnknown
	ErrDeviceOwned    = core.ErrDeviceOwned
	ErrNonceReplay    = core.ErrNonceReplay
	ErrSnapshotAbsent = core.ErrSnapshotAbsent
	ErrBlobAbsent     = core.ErrBlobAbsent
)

// Device 是设备标识与它绑定的公钥；绑定在首次写入时建立，之后不可更换。
type Device = db.Device

// Lane 是 namespace 下的一条只追加车道；head 由快照文件推导。
type Lane struct {
	Namespace string
	DeviceID  string
	PubKey    string
	Head      uint64
	Tags      map[string]uint64
}

// Ref 是车道的字符串标识，"namespace/deviceId"。
func (l Lane) Ref() string { return l.Namespace + "/" + l.DeviceID }

// Store 是数据目录的句柄。mu 串行化写入与裁剪；
// 快照文件不可变，读取路径不持锁。
type Store struct {
	dir    string
	db     *db.DB
	mu     sync.Mutex
	retain int
	gc     bool
	// nonce 只需保证运行期内单调；重启后归零不会放行任何改写，因为
	// 提交还要匹配当前 head。
	nonces map[string]uint64
}

// Open 打开或初始化数据目录。
func Open(dir string) (*Store, error) {
	for _, sub := range []string{"", "namespaces", "blobs", "tmp"} {
		path := filepath.Join(dir, sub)
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", path, err)
		}
		// 目录只对属主可见，与快照文件的 0600 保持一致。
		if err := os.Chmod(path, 0o700); err != nil {
			return nil, fmt.Errorf("tighten %s: %w", path, err)
		}
	}
	meta, err := db.Open(dir)
	if err != nil {
		return nil, err
	}
	return &Store{dir: dir, db: meta, nonces: map[string]uint64{}}, nil
}

// Close 关闭元数据库。
func (s *Store) Close() error { return s.db.Close() }

// SetRetain 设置每条车道保留的快照数，0 表示全部保留。
func (s *Store) SetRetain(retain int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retain = retain
}

// Probe 检查数据目录与元数据库仍可用，供 /readyz 使用。
func (s *Store) Probe() error {
	for _, sub := range []string{"namespaces", "blobs", "tmp"} {
		if _, err := os.ReadDir(filepath.Join(s.dir, sub)); err != nil {
			return err
		}
	}
	return s.db.Probe()
}

// Device 返回设备绑定。
func (s *Store) Device(deviceID string) (Device, bool) {
	device, exists, err := s.db.Device(deviceID)
	if err != nil {
		return Device{}, false
	}
	return device, exists
}

// Devices 返回全部设备绑定。
func (s *Store) Devices() ([]Device, error) { return s.db.Devices() }

// Lane 返回车道；没有快照时视为不存在。
func (s *Store) Lane(namespace, deviceID string) (Lane, bool) {
	head, err := s.head(namespace, deviceID)
	if err != nil || head == 0 {
		return Lane{}, false
	}
	device, _, err := s.db.Device(deviceID)
	if err != nil {
		return Lane{}, false
	}
	tags, err := s.db.Tags(namespace, deviceID)
	if err != nil {
		return Lane{}, false
	}
	return Lane{Namespace: namespace, DeviceID: deviceID, PubKey: device.PubKey, Head: head, Tags: tags}, true
}

// head 是目录里最大的快照号。
func (s *Store) head(namespace, deviceID string) (uint64, error) {
	metas, err := s.ListSnapshots(namespace, deviceID, 1)
	if err != nil {
		return 0, err
	}
	if len(metas) == 0 {
		return 0, nil
	}
	return metas[0].Seq, nil
}

// Lanes 返回全部分区下已有快照的车道。
func (s *Store) Lanes() []Lane {
	root := filepath.Join(s.dir, "namespaces")
	namespaces, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	devices := map[string]Device{}
	if list, err := s.db.Devices(); err == nil {
		for _, device := range list {
			devices[device.DeviceID] = device
		}
	}
	tags, err := s.db.AllTags()
	if err != nil {
		tags = map[string]map[string]uint64{}
	}
	lanes := make([]Lane, 0, len(devices))
	for _, namespace := range namespaces {
		if !namespace.IsDir() {
			continue
		}
		devicesInNamespace, err := os.ReadDir(filepath.Join(root, namespace.Name()))
		if err != nil {
			continue
		}
		for _, deviceDir := range devicesInNamespace {
			if !deviceDir.IsDir() {
				continue
			}
			deviceID := deviceDir.Name()
			head, err := s.head(namespace.Name(), deviceID)
			if err != nil || head == 0 {
				continue
			}
			laneTags := tags[namespace.Name()+"/"+deviceID]
			if laneTags == nil {
				laneTags = map[string]uint64{}
			}
			lanes = append(lanes, Lane{
				Namespace: namespace.Name(), DeviceID: deviceID,
				PubKey: devices[deviceID].PubKey, Head: head, Tags: laneTags,
			})
		}
	}
	sort.Slice(lanes, func(i, j int) bool {
		if lanes[i].Namespace != lanes[j].Namespace {
			return lanes[i].Namespace < lanes[j].Namespace
		}
		return lanes[i].DeviceID < lanes[j].DeviceID
	})
	return lanes
}

// Result 是一次提交的结果。
type Result struct {
	Seq       uint64
	CreatedAt int64
	// Parent 是本次提交实际使用的父序号：空车道强制为 0，
	// 客户端据此判断是否发生了「换车道」重置。
	Parent   uint64
	Head     uint64
	Appended bool
}

// Commit 校验并追加一条快照；首次写入把 deviceId 绑定到该公钥。
func (s *Store) Commit(namespace, deviceID, pubkey string, request core.CommitRequest) (Result, error) {
	if err := core.ValidateFiles(request.Files); err != nil {
		return Result{}, core.Fail(422, "MANIFEST_INVALID", "app.error.manifest_invalid", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.db.BindDevice(deviceID, pubkey); err != nil {
		return Result{}, err
	}
	head, err := s.head(namespace, deviceID)
	if err != nil {
		return Result{}, err
	}
	// 空车道没有可覆盖的内容，忽略请求里的 parent：换 deviceId 或 namespace
	// 后客户端可以直接推，不必先 down 把本地 seq 归零。
	// force 让客户端无视本地 seq，一律以当前 head 为父追加。
	if !request.Force && head > 0 && request.Parent != head {
		return Result{Head: head}, core.Fail(412, "REF_MOVED", "app.error.ref_moved", request.Parent, head)
	}
	lane := namespace + "/" + deviceID
	if request.Nonce <= s.nonces[lane] {
		return Result{}, ErrNonceReplay
	}
	for _, file := range request.Files {
		if err := s.checkBlob(file.SHA256, file.Size); err != nil {
			return Result{}, err
		}
	}
	if head > 0 {
		previous, err := s.ReadSnapshot(namespace, deviceID, head)
		if err != nil {
			return Result{}, err
		}
		if sameFiles(previous.Files, request.Files) {
			s.nonces[lane] = request.Nonce
			return Result{Seq: head, CreatedAt: previous.CreatedAt, Parent: head, Head: head}, nil
		}
	}
	seq := head + 1
	meta := Meta{Seq: seq, CreatedAt: time.Now().Unix(), Parent: head, Nonce: request.Nonce,
		TotalBytes: totalBytes(request.Files), FileCount: len(request.Files)}
	if err := s.writeSnapshot(namespace, deviceID, meta, request.Files); err != nil {
		return Result{}, err
	}
	s.nonces[lane] = request.Nonce
	// 裁剪失败不影响提交本身：孤儿快照不影响正确性，回收会处理 blob
	if pinned, err := s.tagSeqs(namespace, deviceID); err == nil {
		_ = s.pruneLocked(namespace, deviceID, s.retain, pinned)
	}
	return Result{Seq: seq, CreatedAt: meta.CreatedAt, Parent: head, Head: seq, Appended: true}, nil
}

// Tag 给快照命名：每条快照最多一个标签，同名标签改指向。
func (s *Store) Tag(namespace, deviceID, name string, seq uint64) error {
	if !tagPattern.MatchString(name) {
		return core.Fail(422, "TAG_INVALID", "app.error.tag_invalid")
	}
	lane, ok := s.Lane(namespace, deviceID)
	if !ok {
		return ErrLaneUnknown
	}
	if seq == 0 || seq > lane.Head {
		return core.Fail(404, "SNAPSHOT_NOT_FOUND", "app.error.snapshot_missing", seq)
	}
	if _, err := os.Stat(s.snapshotPath(namespace, deviceID, seq)); err != nil {
		return ErrSnapshotAbsent
	}
	return s.db.SetTag(namespace, deviceID, name, seq)
}

// Untag 删除标签。
func (s *Store) Untag(namespace, deviceID, name string) error {
	removed, err := s.db.DeleteTag(namespace, deviceID, name)
	if err != nil {
		return err
	}
	if !removed {
		return core.Fail(404, "TAG_NOT_FOUND", "app.error.tag_missing", name)
	}
	return nil
}

// Usage 汇总设备、车道、快照与 blob 的规模。
func (s *Store) Usage() (devices, lanes, snapshots int, blobs int, blobBytes int64, err error) {
	if devices, err = s.db.DeviceCount(); err != nil {
		return 0, 0, 0, 0, 0, err
	}
	list := s.Lanes()
	lanes = len(list)
	for _, lane := range list {
		metas, err := s.ListSnapshots(lane.Namespace, lane.DeviceID, 1<<20)
		if err != nil {
			return 0, 0, 0, 0, 0, err
		}
		snapshots += len(metas)
	}
	blobs, blobBytes, err = s.countBlobs()
	return devices, lanes, snapshots, blobs, blobBytes, err
}
