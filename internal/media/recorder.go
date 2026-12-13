package media

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// RecordVideo records a short MP4 video clip (with audio) into snapshots/.
func RecordVideo(cameraIP, username, password string, durationSeconds int) (string, error) {
	now := time.Now()
	filename := fmt.Sprintf("snapshots/alert_%s_%03d.mp4",
		now.Format("20060102_150405"),
		now.Nanosecond()/1e6,
	)
	return RecordVideoToPath(context.Background(), cameraIP, username, password, durationSeconds, filename)
}

// RecordVideoToPath records an RTSP video clip (with AAC audio) to a specific destination path with timeout protection.
func RecordVideoToPath(parentCtx context.Context, cameraIP, username, password string, durationSeconds int, destPath string) (string, error) {
	if durationSeconds <= 0 {
		durationSeconds = 10
	}

	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return "", fmt.Errorf("failed to create directory: %w", err)
	}

	absPath, err := filepath.Abs(destPath)
	if err != nil {
		absPath = destPath
	}

	safePassword := url.QueryEscape(password)
	rtspURL := fmt.Sprintf("rtsp://%s:%s@%s:554/Streaming/Channels/101", username, safePassword, cameraIP)

	// Hard timeout so FFmpeg can never hang indefinitely
	timeout := time.Duration(durationSeconds+25) * time.Second
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	durationArg := fmt.Sprintf("%d", durationSeconds)
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-rw_timeout", "15000000",
		"-i", rtspURL,
		"-t", durationArg,
		"-c:v", "copy",
		"-c:a", "aac",
		"-b:a", "64k",
		"-movflags", "+faststart",
		absPath,
	)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	log.Printf("FFmpeg: Starting video+audio recording (%ds) -> %s", durationSeconds, filepath.Base(absPath))

	if err := cmd.Run(); err != nil {
		_ = os.Remove(absPath)
		return "", fmt.Errorf("ffmpeg recording failed: %v | Details: %s", err, stderr.String())
	}

	log.Printf("FFmpeg: Video recorded successfully: %s", filepath.Base(absPath))
	return absPath, nil
}
