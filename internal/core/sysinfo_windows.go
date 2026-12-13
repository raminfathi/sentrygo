//go:build windows

package core

import "fmt"

type HostMetrics struct {
	CPUTempC   float64
	RAMUsedPct float64
	RAMUsedMB  int
	RAMTotalMB int
}

func GetHostMetrics() HostMetrics {
	return HostMetrics{}
}

func RebootHost() error {
	return fmt.Errorf("ری‌استارت خودکار فقط روی سرور مانجارو (لینوکس) پشتیبانی می‌شود")
}
