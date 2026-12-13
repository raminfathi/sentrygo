package core

import (
	"context"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PresenceService struct {
	mu          sync.RWMutex
	lastSeen    map[string]time.Time
	graceWindow time.Duration
}

func NewPresenceService() *PresenceService {
	return &PresenceService{
		lastSeen:    make(map[string]time.Time),
		graceWindow: 5 * time.Minute, // Handles phone Wi-Fi sleep cleanly
	}
}

func (p *PresenceService) GetConfiguredIPs() []string {
	raw := os.Getenv("HOME_DEVICE_IPS")
	var ips []string
	for _, part := range strings.Split(raw, ",") {
		ip := strings.TrimSpace(part)
		if ip != "" {
			ips = append(ips, ip)
		}
	}
	return ips
}

func (p *PresenceService) IsNightGuardEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("NIGHT_GUARD_ENABLED")))
	return val == "true" || val == "1"
}

func (p *PresenceService) IsNightRequireConfirm() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("NIGHT_REQUIRE_CONFIRM")))
	if val == "" {
		return true
	}
	return val == "true" || val == "1"
}

func (p *PresenceService) GetNightConfirmSeconds() int {
	val := strings.TrimSpace(os.Getenv("NIGHT_CONFIRM_SECONDS"))
	n, err := strconv.Atoi(val)
	if err != nil || n < 10 {
		return 45
	}
	return n
}

// IsNightWindow checks whether `now` falls inside NIGHT_START .. NIGHT_END (e.g., 00:00 to 06:00 or 23:30 to 06:30).
func (p *PresenceService) IsNightWindow(now time.Time) bool {
	startStr := strings.TrimSpace(os.Getenv("NIGHT_START"))
	if startStr == "" {
		startStr = "00:00"
	}
	endStr := strings.TrimSpace(os.Getenv("NIGHT_END"))
	if endStr == "" {
		endStr = "06:00"
	}

	startMin, ok1 := parseHHMM(startStr)
	endMin, ok2 := parseHHMM(endStr)
	if !ok1 || !ok2 {
		return false
	}

	curMin := now.Hour()*60 + now.Minute()

	if startMin <= endMin {
		// Same-day range, e.g. 00:00 -> 06:00
		return curMin >= startMin && curMin < endMin
	}
	// Overnight range crossing midnight, e.g. 23:30 -> 06:00
	return curMin >= startMin || curMin < endMin
}

func parseHHMM(s string) (int, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// StartMonitor periodically checks whether configured home phones are connected to Wi-Fi.
func (p *PresenceService) StartMonitor(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()

		p.ScanNow(ctx)

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				p.ScanNow(ctx)
			}
		}
	}()
}

// ScanNow actively checks all configured home device IPs.
func (p *PresenceService) ScanNow(ctx context.Context) {
	ips := p.GetConfiguredIPs()
	if len(ips) == 0 {
		return
	}

	arpActive := readLinuxARPReachable()

	for _, ip := range ips {
		if arpActive[ip] || pingHost(ctx, ip) {
			p.mu.Lock()
			p.lastSeen[ip] = time.Now()
			p.mu.Unlock()
		}
	}
}

// IsAnyoneHome returns true if at least one configured phone was seen on local Wi-Fi within the grace window.
func (p *PresenceService) IsAnyoneHome() (bool, []string) {
	ips := p.GetConfiguredIPs()
	if len(ips) == 0 {
		return false, nil
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	var active []string
	now := time.Now()
	for _, ip := range ips {
		if ts, ok := p.lastSeen[ip]; ok && now.Sub(ts) <= p.graceWindow {
			active = append(active, ip)
		}
	}
	return len(active) > 0, active
}

func pingHost(ctx context.Context, ip string) bool {
	pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(pCtx, "ping", "-n", "1", "-w", "1000", ip)
	} else {
		// Linux / Manjaro
		cmd = exec.CommandContext(pCtx, "ping", "-c", "1", "-W", "1", ip)
	}
	return cmd.Run() == nil
}

func readLinuxARPReachable() map[string]bool {
	result := make(map[string]bool)
	if runtime.GOOS != "linux" {
		return result
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "ip", "neigh", "show").Output()
	if err != nil {
		log.Printf("Presence ARP check skipped: %v", err)
		return result
	}

	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		ip := fields[0]
		state := fields[len(fields)-1]
		if state == "REACHABLE" || state == "DELAY" || state == "PROBE" {
			result[ip] = true
		}
	}
	return result
}
