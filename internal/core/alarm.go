package core

import (
	"context"
	"log"
	"os"
	"os/exec"
	"sync"
	"time"
)

type AlarmService struct {
	mu        sync.Mutex
	playing   bool
	cancel    context.CancelFunc
	soundPath string
}

func NewAlarmService(soundPath string) *AlarmService {
	if soundPath == "" {
		soundPath = "assets/alarm.mp3"
	}
	return &AlarmService{
		soundPath: soundPath,
	}
}

func (a *AlarmService) IsPlaying() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.playing
}

// Start plays the alarm siren on the host speaker (Manjaro PipeWire/PulseAudio/FFplay).
func (a *AlarmService) Start() {
	a.mu.Lock()
	if a.playing {
		a.mu.Unlock()
		return
	}

	// Safety limit: auto-stop alarm after 5 minutes
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	a.cancel = cancel
	a.playing = true
	soundPath := os.Getenv("ALARM_SOUND_PATH")
	if soundPath == "" {
		soundPath = a.soundPath
	}
	a.mu.Unlock()

	log.Println("🔊 آژیر سیستم فعال شد!")

	go func() {
		defer func() {
			a.mu.Lock()
			a.playing = false
			a.cancel = nil
			a.mu.Unlock()
			log.Println("🔇 آژیر سیستم متوقف شد.")
		}()

		// Check if custom alarm audio file exists
		if _, err := os.Stat(soundPath); err == nil {
			a.playAudioFileLoop(ctx, soundPath)
			return
		}

		// Fallback: synthesize a loud alternating siren using ffplay (built into ffmpeg)
		a.playSynthSiren(ctx)
	}()
}

func (a *AlarmService) playAudioFileLoop(ctx context.Context, path string) {
	if _, err := exec.LookPath("ffplay"); err == nil {
		cmd := exec.CommandContext(ctx, "ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", "-loop", "0", path)
		_ = cmd.Run()
		return
	}

	// Fallback for Manjaro PipeWire / PulseAudio players
	player := ""
	if _, err := exec.LookPath("pw-play"); err == nil {
		player = "pw-play"
	} else if _, err := exec.LookPath("paplay"); err == nil {
		player = "paplay"
	}

	if player == "" {
		log.Println("❌ هیچ پخش‌کننده صوتی (ffplay / pw-play / paplay) برای آژیر یافت نشد.")
		return
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
			cmd := exec.CommandContext(ctx, player, path)
			if err := cmd.Run(); err != nil {
				return
			}
		}
	}
}

func (a *AlarmService) playSynthSiren(ctx context.Context) {
	if _, err := exec.LookPath("ffplay"); err != nil {
		log.Println("❌ برای پخش آژیر پیش‌فرض، ffplay نصب نیست و فایل assets/alarm.mp3 هم وجود ندارد.")
		return
	}

	// Alternating high/low siren tone using FFmpeg lavfi
	for {
		select {
		case <-ctx.Done():
			return
		default:
			cmd1 := exec.CommandContext(ctx, "ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet",
				"-f", "lavfi", "-i", "sine=frequency=960:duration=0.45")
			if err := cmd1.Run(); err != nil || ctx.Err() != nil {
				return
			}
			cmd2 := exec.CommandContext(ctx, "ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet",
				"-f", "lavfi", "-i", "sine=frequency=720:duration=0.45")
			if err := cmd2.Run(); err != nil || ctx.Err() != nil {
				return
			}
		}
	}
}

// Stop immediately stops the siren.
func (a *AlarmService) Stop() {
	a.mu.Lock()
	cancel := a.cancel
	a.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}
