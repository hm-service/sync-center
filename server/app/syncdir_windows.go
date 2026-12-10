//go:build windows

package app

// syncDir 在 Windows 上是空操作：系统不支持对目录 fsync，rename 已保证原子可见。
func syncDir(string) error { return nil }
