//go:build linux

package core

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type HostMetrics struct {
	CPUTempC   float64
	RAMUsedPct float64
	RAMUsedMB  int
	RAMTotalMB int
}

func GetHostMetrics() HostMetrics {
	var m HostMetrics

	// 1. Read CPU temperature from Linux thermal zones
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	for _, z := range zones {
		raw, err := os.ReadFile(z)
		if err != nil {
			continue
		}
		val, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err == nil && val > 0 {
			if val > 1000 {
				val = val / 1000.0
			}
			if val > 10 && val < 120 {
				m.CPUTempC = val
				break
			}
		}
	}

	// 2. Read RAM usage from /proc/meminfo
	if f, err := os.Open("/proc/meminfo"); err == nil {
		defer f.Close()
		var totalKB, availKB float64
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			val, _ := strconv.ParseFloat(fields[1], 64)
			if strings.HasPrefix(line, "MemTotal:") {
				totalKB = val
			} else if strings.HasPrefix(line, "MemAvailable:") {
				availKB = val
			}
		}
		if totalKB > 0 {
			usedKB := totalKB - availKB
			m.RAMTotalMB = int(totalKB / 1024)
			m.RAMUsedMB = int(usedKB / 1024)
			m.RAMUsedPct = (usedKB / totalKB) * 100.0
		}
	}

	return m
}

// RebootHost reboots the Manjaro Linux PC cleanly.
func RebootHost() error {
	// First try direct logind/polkit systemctl reboot (works in active user sessions)
	if err := exec.Command("systemctl", "reboot").Run(); err == nil {
		return nil
	}
	// Fallback to passwordless sudoers rule
	if err := exec.Command("sudo", "-n", "/usr/bin/systemctl", "reboot").Run(); err == nil {
		return nil
	}
	return fmt.Errorf("دسترسی ری‌استارت سیستم وجود ندارد؛ لطفاً قانون sudoers مانجارو را تنظیم کنید")
}
