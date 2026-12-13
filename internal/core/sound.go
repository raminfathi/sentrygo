package core

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type SoundMonitor struct {
	rtspURL     string
	onLoudSound func(db float64, clipPath string)

	mu          sync.RWMutex
	active      bool
	currentDB   float64
	lastTrigger time.Time
}

func NewSoundMonitor(rtspURL string, onLoudSound func(db float64, clipPath string)) *SoundMonitor {
	return &SoundMonitor{
		rtspURL:     rtspURL,
		onLoudSound: onLoudSound,
		currentDB:   -90,
	}
}

func (s *SoundMonitor) IsActive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.active
}

func (s *SoundMonitor) GetCurrentDB() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.currentDB
}

func (s *SoundMonitor) isEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("SOUND_DETECT_ENABLED")))
	return v == "true" || v == "1"
}

func (s *SoundMonitor) isInWindow(now time.Time) bool {
	startStr := strings.TrimSpace(os.Getenv("SOUND_START"))
	if startStr == "" {
		startStr = "01:00"
	}
	endStr := strings.TrimSpace(os.Getenv("SOUND_END"))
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
		return curMin >= startMin && curMin < endMin
	}
	return curMin >= startMin || curMin < endMin
}

func (s *SoundMonitor) getThresholdDB() float64 {
	raw := strings.TrimSpace(os.Getenv("SOUND_THRESHOLD_DB"))
	if raw == "" {
		return -18.0
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v > 0 || v < -60 {
		return -18.0
	}
	return v
}

func (s *SoundMonitor) getClipSeconds() int {
	raw := strings.TrimSpace(os.Getenv("SOUND_CLIP_SECONDS"))
	n, err := strconv.Atoi(raw)
	if err != nil || n < 5 || n > 60 {
		return 12
	}
	return n
}

// Start runs a lightweight scheduler: only connects to camera audio stream during the night sound window.
func (s *SoundMonitor) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}

			if !s.isEnabled() || !s.isInWindow(time.Now()) {
				s.mu.Lock()
				s.active = false
				s.currentDB = -90
				s.mu.Unlock()

				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
					continue
				}
			}

			// Inside sound monitoring window -> run ultra-lightweight audio-only (-vn) reader
			s.listenLoop(ctx)

			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}()
}

func (s *SoundMonitor) listenLoop(parentCtx context.Context) {
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	// Watcher to disconnect automatically when leaving the night window or toggled off
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.isEnabled() || !s.isInWindow(time.Now()) {
					log.Println("🔇 پایان بازه پایش صدای شبانه؛ قطع اتصال صوتی دوربین.")
					cancel()
					return
				}
			}
		}
	}()

	// Audio-only (-vn) 8kHz mono PCM pipe -> < 1% CPU!
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-rw_timeout", "15000000",
		"-i", s.rtspURL,
		"-vn",
		"-ac", "1",
		"-ar", "8000",
		"-f", "s16le",
		"pipe:1",
	)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("⚠️ خطا در شروع پایش صدای شبانه: %v", err)
		return
	}

	s.mu.Lock()
	s.active = true
	s.mu.Unlock()
	log.Println("👂 پایش صدای شدید شبانه فعال شد (مصرف پردازنده ناچیز).")

	defer func() {
		_ = cmd.Wait()
		s.mu.Lock()
		s.active = false
		s.mu.Unlock()
	}()

	// 0.5 second chunks: 4000 samples * 2 bytes (int16) = 8000 bytes
	buf := make([]byte, 8000)
	consecutiveLoud := 0

	for {
		_, err := io.ReadFull(stdout, buf)
		if err != nil {
			return
		}

		// Calculate RMS dBFS
		var sumSq float64
		sampleCount := len(buf) / 2
		for i := 0; i < len(buf); i += 2 {
			sample := int16(binary.LittleEndian.Uint16(buf[i : i+2]))
			norm := float64(sample) / 32768.0
			sumSq += norm * norm
		}
		rms := math.Sqrt(sumSq / float64(sampleCount))
		db := -90.0
		if rms > 1e-6 {
			db = 20.0 * math.Log10(rms)
		}

		s.mu.Lock()
		s.currentDB = db
		s.mu.Unlock()

		threshold := s.getThresholdDB()
		if db >= threshold {
			consecutiveLoud++
		} else {
			consecutiveLoud = 0
		}

		// Require ~1 second (2 chunks) or a very sharp loud spike (+4dB above threshold) to avoid single-packet glitches
		if consecutiveLoud >= 2 || db >= threshold+4.0 {
			consecutiveLoud = 0

			s.mu.Lock()
			if time.Since(s.lastTrigger) < 60*time.Second {
				s.mu.Unlock()
				continue
			}
			s.lastTrigger = time.Now()
			s.mu.Unlock()

			log.Printf("🔊 صدای شدید شبانه تشخیص داده شد! شدت: %.1f dB (آستانه: %.1f dB)", db, threshold)
			go s.captureAndNotify(db)
		}
	}
}

func (s *SoundMonitor) captureAndNotify(peakDB float64) {
	saveDir := filepath.Join("archive", "sounds")
	if err := os.MkdirAll(saveDir, 0755); err != nil {
		return
	}

	clipSec := s.getClipSeconds()
	clipPath := filepath.Join(saveDir, fmt.Sprintf("sound_%s.mp3", time.Now().Format("2006-01-02_15-04-05")))

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(clipSec+20)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-rw_timeout", "15000000",
		"-i", s.rtspURL,
		"-t", strconv.Itoa(clipSec),
		"-vn",
		"-c:a", "libmp3lame",
		"-b:a", "64k",
		clipPath,
	)

	if err := cmd.Run(); err != nil {
		log.Printf("❌ خطا در ذخیره کلیپ صدای شدید شبانه: %v", err)
		_ = os.Remove(clipPath)
		return
	}

	log.Printf("💾 کلیپ صدای شبانه ذخیره شد: %s", clipPath)
	if s.onLoudSound != nil {
		s.onLoudSound(peakDB, clipPath)
	}
}
