//go:build !windows

package core

import "syscall"

// GetDiskUsage returns used percentage, free GB, and total GB for the filesystem containing path.
func GetDiskUsage(path string) (usedPercent float64, freeGB float64, totalGB float64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, 0
	}
	total := float64(stat.Blocks) * float64(stat.Bsize)
	free := float64(stat.Bavail) * float64(stat.Bsize)
	if total <= 0 {
		return 0, 0, 0
	}
	used := total - free
	const gb = 1024 * 1024 * 1024
	return (used / total) * 100.0, free / gb, total / gb
}
