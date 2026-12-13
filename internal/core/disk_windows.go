//go:build windows

package core

import (
	"syscall"
	"unsafe"
)

func GetDiskUsage(path string) (usedPercent float64, freeGB float64, totalGB float64) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	getDiskFreeSpaceEx := kernel32.NewProc("GetDiskFreeSpaceExW")

	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, 0
	}

	var freeBytesAvailable, totalBytes, totalFreeBytes uint64
	r1, _, _ := getDiskFreeSpaceEx.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeBytesAvailable)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFreeBytes)),
	)
	if r1 == 0 || totalBytes == 0 {
		return 0, 0, 0
	}

	const gb = 1024 * 1024 * 1024
	used := float64(totalBytes - freeBytesAvailable)
	return (used / float64(totalBytes)) * 100.0, float64(freeBytesAvailable) / gb, float64(totalBytes) / gb
}
