package app

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"sync-center/core"
)

const GarbageGrace = time.Hour

// CollectGarbage 阻塞等待清理权，供 gc 子命令使用。
// 全程持写锁并持独占 flock，请求会排队，引用集不会在扫描与删除之间变化。
func (d *Data) CollectGarbage(grace time.Duration) (int, error) {
	d.gcMu.Lock()
	defer d.gcMu.Unlock()
	return d.collectGarbageGuarded(grace)
}

// TryCollectGarbage 已有清理在跑、或拿不到写锁时返回 ran=false，不阻塞等待。
// 只尝试一次，不等请求结束：等多久由客户端决定，不能让回收卡在这里。
func (d *Data) TryCollectGarbage(grace time.Duration) (removed int, ran bool, err error) {
	if !d.gcMu.TryLock() {
		return 0, false, nil
	}
	defer d.gcMu.Unlock()
	if !d.Guard.TryLock() {
		return 0, false, nil
	}
	defer d.Guard.Unlock()
	removed, err = d.collectGarbage(grace)
	return removed, true, err
}

// collectGarbageGuarded 先持写锁再取独占 flock，与 Commit 的加锁顺序一致，
// 否则提交持共享锁、回收持写锁会让两者互等。
func (d *Data) collectGarbageGuarded(grace time.Duration) (int, error) {
	d.Guard.Lock()
	defer d.Guard.Unlock()
	return d.collectGarbage(grace)
}

func (d *Data) collectGarbage(grace time.Duration) (int, error) {
	// 旧布局与 Python 原型的快照都在 sync.db 里，看不见这些引用就删 blob 是不可恢复的
	if _, err := os.Stat(filepath.Join(d.dir, "sync.db")); err == nil {
		return 0, fmt.Errorf("found sync.db in %s: it belongs to another layout, refusing to delete blobs", d.dir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}

	lock, err := d.Snapshots.LockAll()
	if err != nil {
		return 0, err
	}
	defer lock.Close()

	referenced := make(map[string]bool)
	err = d.Snapshots.EachManifest(func(manifest core.Manifest) error {
		for _, entry := range manifest.Files {
			referenced[entry.Hash] = true
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return d.Blobs.Collect(referenced, time.Now().Add(-grace))
}
