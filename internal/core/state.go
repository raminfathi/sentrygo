package core

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type persistedState struct {
	Armed     bool      `json:"armed"`
	LastActor string    `json:"last_actor"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SystemState struct {
	mu        sync.RWMutex
	armed     bool
	lastActor string
	updatedAt time.Time
	filePath  string
}

func NewSystemState() *SystemState {
	s := &SystemState{
		armed:     true,
		lastActor: "سیستم (راه‌اندازی اولیه)",
		updatedAt: time.Now(),
		filePath:  filepath.Join("data", "state.json"),
	}
	s.load()
	return s
}

func (s *SystemState) load() {
	data, err := os.ReadFile(s.filePath)
	if err != nil {
		// No previous state saved; persist initial default
		s.saveLocked()
		return
	}
	var ps persistedState
	if err := json.Unmarshal(data, &ps); err == nil {
		s.armed = ps.Armed
		if ps.LastActor != "" {
			s.lastActor = ps.LastActor
		}
		if !ps.UpdatedAt.IsZero() {
			s.updatedAt = ps.UpdatedAt
		}
		log.Printf("Restored system state: armed=%v (last actor: %s)", s.armed, s.lastActor)
	}
}

func (s *SystemState) saveLocked() {
	_ = os.MkdirAll(filepath.Dir(s.filePath), 0755)
	ps := persistedState{
		Armed:     s.armed,
		LastActor: s.lastActor,
		UpdatedAt: s.updatedAt,
	}
	if data, err := json.MarshalIndent(ps, "", "  "); err == nil {
		_ = os.WriteFile(s.filePath, data, 0644)
	}
}

func (s *SystemState) Arm(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armed = true
	s.lastActor = source
	s.updatedAt = time.Now()
	s.saveLocked()
}

func (s *SystemState) Disarm(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.armed = false
	s.lastActor = source
	s.updatedAt = time.Now()
	s.saveLocked()
}

func (s *SystemState) IsArmed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.armed
}

func (s *SystemState) GetLastActor() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastActor
}

func (s *SystemState) GetUpdatedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.updatedAt
}

// ---------------------------------------------------------
// In-Memory Ring Buffer for Web Dashboard Live Logs
// ---------------------------------------------------------

type logRingBuffer struct {
	mu    sync.RWMutex
	lines []string
	max   int
}

var globalLogBuf = &logRingBuffer{max: 250}

func (b *logRingBuffer) Write(p []byte) (int, error) {
	text := strings.TrimRight(string(p), "\r\n")
	if text != "" {
		b.mu.Lock()
		for _, line := range strings.Split(text, "\n") {
			b.lines = append(b.lines, line)
		}
		if len(b.lines) > b.max {
			b.lines = b.lines[len(b.lines)-b.max:]
		}
		b.mu.Unlock()
	}
	return len(p), nil
}

// SetupLogger duplicates standard log output into memory so the web dashboard can display live logs.
func SetupLogger() {
	log.SetFlags(log.Ldate | log.Ltime)
	log.SetOutput(io.MultiWriter(os.Stderr, globalLogBuf))
}

// GetRecentLogs returns up to the last `limit` log lines.
func GetRecentLogs(limit int) []string {
	globalLogBuf.mu.RLock()
	defer globalLogBuf.mu.RUnlock()

	n := len(globalLogBuf.lines)
	if limit <= 0 || limit > n {
		limit = n
	}
	result := make([]string, limit)
	copy(result, globalLogBuf.lines[n-limit:])
	return result
}
