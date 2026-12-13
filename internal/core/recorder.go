package core

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	recMu           sync.Mutex
	cancelRecording context.CancelFunc
	recDone         chan struct{}
)

func StartContinuousRecording(rtspURL, saveDir string) {
	if err := os.MkdirAll(saveDir, 0755); err != nil {
		log.Printf("❌ خطا در ساخت پوشه ضبط: %v", err)
		return
	}

	recMu.Lock()
	if cancelRecording != nil {
		cancelRecording()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancelRecording = cancel
	done := make(chan struct{})
	recDone = done
	recMu.Unlock()

	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				log.Println("🛑 فرآیند ضبط ۲۴ ساعته متوقف شد.")
				return
			default:
				log.Println("🎥 شروع ضبط ۲۴ ساعته دوربین (با صدا)...")

				cleanSaveDir := strings.ReplaceAll(saveDir, "\\", "/")
				cleanSaveDir = strings.TrimSuffix(cleanSaveDir, "/")
				outputPattern := cleanSaveDir + "/record_%Y-%m-%d_%H-%M-%S.mkv"

				// Record video copy + transcode G.711 camera mic audio to AAC cleanly
				cmd := exec.Command("ffmpeg",
					"-hide_banner",
					"-loglevel", "warning",
					"-rtsp_transport", "tcp",
					"-rw_timeout", "15000000",
					"-i", rtspURL,
					"-c:v", "copy",
					"-c:a", "aac",
					"-b:a", "64k",
					"-f", "segment",
					"-segment_time", "900",
					"-reset_timestamps", "1",
					"-strftime", "1",
					outputPattern,
				)

				stdin, err := cmd.StdinPipe()
				if err != nil {
					log.Printf("❌ خطا در ایجاد StdinPipe برای FFmpeg: %v", err)
					time.Sleep(5 * time.Second)
					continue
				}

				if err := cmd.Start(); err != nil {
					log.Printf("❌ خطا در اجرای FFmpeg برای ضبط ۲۴ ساعته: %v", err)
					time.Sleep(5 * time.Second)
					continue
				}

				waitCh := make(chan error, 1)
				go func() {
					waitCh <- cmd.Wait()
				}()

				select {
				case <-ctx.Done():
					// Ask FFmpeg gracefully to finalize the MKV file
					_, _ = io.WriteString(stdin, "q\n")
					_ = stdin.Close()
					select {
					case <-waitCh:
					case <-time.After(4 * time.Second):
						_ = cmd.Process.Kill()
						<-waitCh
					}
					log.Println("🛑 فایل ضبط ۲۴ ساعته با موفقیت بسته و متوقف شد.")
					return

				case err := <-waitCh:
					_ = stdin.Close()
					if ctx.Err() != nil {
						return
					}
					log.Printf("⚠️ قطعی در ضبط ۲۴ ساعته: %v. تلاش مجدد تا ۵ ثانیه دیگر...", err)
					select {
					case <-ctx.Done():
						return
					case <-time.After(5 * time.Second):
					}
				}
			}
		}
	}()
}

// StopContinuousRecording gracefully stops FFmpeg so the active MKV file is finalized properly.
func StopContinuousRecording() {
	recMu.Lock()
	cancel := cancelRecording
	done := recDone
	cancelRecording = nil
	recDone = nil
	recMu.Unlock()

	if cancel != nil {
		cancel()
		if done != nil {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		}
	}
}

// StartAutoCleanup periodically cleans old recordings, silent detection folders, manual archive files, and stale temp snapshots.
func StartAutoCleanup(saveDir, archiveRoot string, retentionDays int) {
	if retentionDays <= 0 {
		log.Println("⚠️ سیستم پاکسازی خودکار غیرفعال است (RetentionDays <= 0)")
		return
	}

	go func() {
		for {
			log.Printf("🧹 شروع بررسی و پاکسازی فایل‌های قدیمی‌تر از %d روز...", retentionDays)
			cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
			deletedCount := 0

			dirsToClean := []string{saveDir}
			if archiveRoot != "" && filepath.Clean(archiveRoot) != filepath.Clean(saveDir) {
				dirsToClean = append(dirsToClean, archiveRoot)
			}

			for _, dir := range dirsToClean {
				if _, err := os.Stat(dir); err != nil {
					continue
				}
				_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
					if err != nil || info.IsDir() {
						return nil
					}
					name := strings.ToLower(info.Name())
					if strings.HasSuffix(name, ".mkv") || strings.HasSuffix(name, ".mp4") || strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg") {
						if info.ModTime().Before(cutoffTime) {
							if err := os.Remove(path); err == nil {
								deletedCount++
							}
						}
					}
					return nil
				})
				removeEmptySubdirs(dir)
			}

			// Clean orphaned temporary files in snapshots/ older than 2 hours
			tempCutoff := time.Now().Add(-2 * time.Hour)
			if entries, err := os.ReadDir("snapshots"); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					if info, err := e.Info(); err == nil && info.ModTime().Before(tempCutoff) {
						if os.Remove(filepath.Join("snapshots", e.Name())) == nil {
							deletedCount++
						}
					}
				}
			}

			if deletedCount > 0 {
				log.Printf("✅ پاکسازی انجام شد: %d فایل قدیمی حذف گردید.", deletedCount)
			}

			time.Sleep(1 * time.Hour)
		}
	}()
}

func removeEmptySubdirs(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subPath := filepath.Join(root, e.Name())
		subEntries, err := os.ReadDir(subPath)
		if err == nil && len(subEntries) == 0 && e.Name() != "records" {
			_ = os.Remove(subPath)
		}
	}
}
