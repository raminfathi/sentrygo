package media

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

type Service struct {
	ip       string
	username string
	password string
	client   *http.Client
}

func NewService(ip, username, password string) *Service {
	return &Service{
		ip:       ip,
		username: username,
		password: password,
		client: &http.Client{
			Transport: &digest.Transport{
				Username: username,
				Password: password,
			},
			Timeout: 8 * time.Second,
		},
	}
}

// CaptureSingleToPath captures a single JPEG snapshot directly to destPath.
func (s *Service) CaptureSingleToPath(ctx context.Context, destPath string) error {
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	picURL := fmt.Sprintf("http://%s/ISAPI/Streaming/channels/1/picture", s.ip)
	req, err := http.NewRequestWithContext(ctx, "GET", picURL, nil)
	if err != nil {
		return err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("camera returned HTTP %d", resp.StatusCode)
	}

	file, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = io.Copy(file, resp.Body)
	return err
}

// CaptureBurst takes multiple snapshots sequentially into snapshots/.
func (s *Service) CaptureBurst(ctx context.Context, count int, interval time.Duration) ([]string, error) {
	if err := os.MkdirAll("snapshots", 0755); err != nil {
		return nil, fmt.Errorf("failed to create directory: %w", err)
	}

	var capturedFiles []string

	for i := 1; i <= count; i++ {
		now := time.Now()
		filename := fmt.Sprintf("snapshots/alert_%s_%03d_%d.jpg",
			now.Format("20060102_150405"),
			now.Nanosecond()/1e6,
			i,
		)

		if err := s.CaptureSingleToPath(ctx, filename); err != nil {
			log.Printf("Burst: failed to fetch frame %d: %v", i, err)
		} else {
			capturedFiles = append(capturedFiles, filename)
		}

		if i < count && interval > 0 {
			select {
			case <-ctx.Done():
				break
			case <-time.After(interval):
			}
		}
	}

	if len(capturedFiles) == 0 {
		return nil, fmt.Errorf("failed to capture any frames")
	}

	return capturedFiles, nil
}
