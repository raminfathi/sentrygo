package core

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/icholy/digest"
)

// CaptureSilentBurst captures 3 fast JPEGs directly from Hikvision ISAPI snapshot endpoint into <root>/silent/YYYY-MM-DD/.
func CaptureSilentBurst(cameraIP, username, password string) {
	today := time.Now().Format("2006-01-02")
	saveDir := filepath.Join(GetSilentDir(), today)

	if err := os.MkdirAll(saveDir, 0755); err != nil {
		log.Printf("❌ خطا در ساخت پوشه روزانه Silent: %v", err)
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		client := &http.Client{
			Transport: &digest.Transport{
				Username: username,
				Password: password,
			},
			Timeout: 5 * time.Second,
		}

		picURL := fmt.Sprintf("http://%s/ISAPI/Streaming/channels/1/picture", cameraIP)
		timestamp := time.Now().Format("15-04-05")
		saved := 0

		for i := 1; i <= 3; i++ {
			req, err := http.NewRequestWithContext(ctx, "GET", picURL, nil)
			if err != nil {
				continue
			}

			resp, err := client.Do(req)
			if err != nil {
				log.Printf("❌ خطا در دریافت فریم %d (Silent): %v", i, err)
				continue
			}

			if resp.StatusCode == http.StatusOK {
				filePath := filepath.Join(saveDir, fmt.Sprintf("event_%s_%02d.jpg", timestamp, i))
				if f, err := os.Create(filePath); err == nil {
					_, _ = io.Copy(f, resp.Body)
					_ = f.Close()
					saved++
				}
			}
			_ = resp.Body.Close()

			if i < 3 {
				time.Sleep(450 * time.Millisecond)
			}
		}

		if saved > 0 {
			log.Printf("📸 %d عکس Silent Detection در %s ذخیره شد.", saved, saveDir)
		}
	}()
}
