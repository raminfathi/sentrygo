package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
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
				log.Printf("🎥 شروع ضبط ۲۴ ساعته دوربین (با صدا) در: %s", saveDir)

				cleanSaveDir := strings.ReplaceAll(saveDir, "\\", "/")
				cleanSaveDir = strings.TrimSuffix(cleanSaveDir, "/")
				outputPattern := cleanSaveDir + "/record_%Y-%m-%d_%H-%M-%S.mkv"

				cmd := exec.Command("ffmpeg",
					"-hide_banner",
					"-loglevel", "error",
					"-rtsp_transport", "tcp",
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

				var stderr bytes.Buffer
				cmd.Stderr = &stderr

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
					errDetail := strings.TrimSpace(stderr.String())
					log.Printf("⚠️ قطعی در ضبط ۲۴ ساعته: %v | جزئیات: %s | تلاش مجدد تا ۵ ثانیه دیگر...", err, errDetail)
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

// StartAutoCleanup cleans all old media under the unified storageRoot AND enforces MIN_FREE_DISK_GB disk quota.
func StartAutoCleanup(storageRoot string, retentionDays int, onQuotaAlert func(msg string)) {
	go func() {
		lastQuotaAlert := time.Time{}

		for {
			// 1. Retention-based cleanup across records/, manual/, silent/, sounds/
			if retentionDays > 0 {
				cutoffTime := time.Now().AddDate(0, 0, -retentionDays)
				deletedCount := 0

				if _, err := os.Stat(storageRoot); err == nil {
					_ = filepath.Walk(storageRoot, func(path string, info os.FileInfo, err error) error {
						if err != nil || info.IsDir() {
							return nil
						}
						name := strings.ToLower(info.Name())
						if strings.HasSuffix(name, ".mkv") || strings.HasSuffix(name, ".mp4") ||
							strings.HasSuffix(name, ".jpg") || strings.HasSuffix(name, ".jpeg") || strings.HasSuffix(name, ".mp3") {
							if info.ModTime().Before(cutoffTime) {
								if os.Remove(path) == nil {
									deletedCount++
								}
							}
						}
						return nil
					})
					removeEmptySilentDateDirs(filepath.Join(storageRoot, "silent"))
				}

				// Clean stale temp alert files in snapshots/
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
					log.Printf("🧹 پاکسازی دوره‌ای: %d فایل قدیمی‌تر از %d روز حذف شد.", deletedCount, retentionDays)
				}
			}

			// 2. Emergency Disk Quota Guard (MIN_FREE_DISK_GB, default 5 GB)
			minFreeGB := 5.0
			if raw := strings.TrimSpace(os.Getenv("MIN_FREE_DISK_GB")); raw != "" {
				if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed > 0 {
					minFreeGB = parsed
				}
			}

			diskCheckDir := storageRoot
			if _, err := os.Stat(diskCheckDir); err != nil {
				diskCheckDir = "."
			}
			_, freeGB, totalGB := GetDiskUsage(diskCheckDir)
			if totalGB > 0 && freeGB < minFreeGB {
				recordsDir := filepath.Join(storageRoot, "records")
				freedFiles := freeOldestRecordings(recordsDir, diskCheckDir, minFreeGB)
				_, newFreeGB, _ := GetDiskUsage(diskCheckDir)
				log.Printf("⚠️ محافظت اضطراری دیسک: فضای آزاد %.1fGB بود؛ %d فایل قدیمی MKV پاک شد (فضای جدید: %.1fGB).", freeGB, freedFiles, newFreeGB)

				if onQuotaAlert != nil && time.Since(lastQuotaAlert) > 6*time.Hour {
					lastQuotaAlert = time.Now()
					onQuotaAlert(fmt.Sprintf("⚠️ هشدار فضای هارد: فضای آزاد به %.1f گیگابایت رسید! سیستم خودکار %d فایل ضبط قدیمی را پاک کرد (فضای آزاد فعلی: %.1f گیگابایت).", freeGB, freedFiles, newFreeGB))
				}
			}

			time.Sleep(15 * time.Minute)
		}
	}()
}

func freeOldestRecordings(recordsDir, diskCheckDir string, targetFreeGB float64) int {
	type fileEntry struct {
		path    string
		modTime time.Time
	}
	var mkvs []fileEntry
	entries, err := os.ReadDir(recordsDir)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".mkv") {
			continue
		}
		if info, err := e.Info(); err == nil {
			if time.Since(info.ModTime()) < 20*time.Minute {
				continue
			}
			mkvs = append(mkvs, fileEntry{
				path:    filepath.Join(recordsDir, e.Name()),
				modTime: info.ModTime(),
			})
		}
	}

	sort.Slice(mkvs, func(i, j int) bool {
		return mkvs[i].modTime.Before(mkvs[j].modTime)
	})

	removed := 0
	for _, f := range mkvs {
		if os.Remove(f.path) == nil {
			removed++
		}
		_, freeGB, _ := GetDiskUsage(diskCheckDir)
		if freeGB >= targetFreeGB+1.0 {
			break
		}
	}
	return removed
}

func removeEmptySilentDateDirs(silentDir string) {
	entries, err := os.ReadDir(silentDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		subPath := filepath.Join(silentDir, e.Name())
		subEntries, err := os.ReadDir(subPath)
		if err == nil && len(subEntries) == 0 {
			_ = os.Remove(subPath)
		}
	}
}
