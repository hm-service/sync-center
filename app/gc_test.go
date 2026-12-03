package app

import (
	"testing"
	"time"
)

func testData(t *testing.T) *Data {
	t.Helper()
	data, err := OpenData(t.TempDir())
	if err != nil {
		t.Fatalf("open data: %v", err)
	}
	return data
}

// 写锁被请求占着时，回收必须立刻返回 ran=false，而不是无限期等下去。
// 早先的实现是 TryLock 拿到 gcMu 之后再阻塞在 Guard.Lock()，
// 期间所有回收调用都只拿到 423 GC_RUNNING，实际什么都没做。
func TestTryCollectGarbageSkipsWhenWriteLockHeld(t *testing.T) {
	data := testData(t)
	data.Guard.RLock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		removed, ran, err := data.TryCollectGarbage(GarbageGrace)
		if err != nil {
			t.Errorf("TryCollectGarbage() error = %v", err)
		}
		if ran || removed != 0 {
			t.Errorf("TryCollectGarbage() = %d, %v, want skipped", removed, ran)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("TryCollectGarbage blocked instead of skipping")
	}
	data.Guard.RUnlock()

	// 读锁释放后应当正常跑起来
	removed, ran, err := data.TryCollectGarbage(GarbageGrace)
	if err != nil || !ran || removed != 0 {
		t.Fatalf("TryCollectGarbage() = %d, %v, %v, want a completed run", removed, ran, err)
	}
}

// CollectGarbage 供 gc 子命令使用，必须等待写锁而不是跳过。
func TestCollectGarbageWaitsForWriteLock(t *testing.T) {
	data := testData(t)
	data.Guard.RLock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := data.CollectGarbage(GarbageGrace); err != nil {
			t.Errorf("CollectGarbage() error = %v", err)
		}
	}()
	select {
	case <-done:
		t.Fatal("CollectGarbage returned while the read lock was held")
	case <-time.After(200 * time.Millisecond):
	}
	data.Guard.RUnlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("CollectGarbage did not finish after the read lock was released")
	}
}
