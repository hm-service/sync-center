//go:build !windows

package app

import "os"

// syncDir 把目录项刷到磁盘，保证 rename 之后的目录结构可恢复。
func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
