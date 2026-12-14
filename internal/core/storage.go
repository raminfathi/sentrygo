package core

import (
	"os"
	"path/filepath"
	"strings"
)

// GetStorageRoot returns the unified root directory for all media (recordings, manual captures, silent bursts, night sounds).
func GetStorageRoot() string {
	raw := strings.TrimSpace(os.Getenv("RECORDING_PATH"))
	if raw == "" {
		return "./archive"
	}

	cleaned := filepath.Clean(raw)
	// Backward compatibility: if old config used "./archive/records", use its parent as unified root
	if strings.EqualFold(filepath.Base(cleaned), "records") {
		parent := filepath.Dir(cleaned)
		if parent != "" && parent != "." {
			return parent
		}
	}
	return cleaned
}

func GetRecordsDir() string {
	return filepath.Join(GetStorageRoot(), "records")
}

func GetManualDir() string {
	return filepath.Join(GetStorageRoot(), "manual")
}

func GetSilentDir() string {
	return filepath.Join(GetStorageRoot(), "silent")
}

func GetSoundsDir() string {
	return filepath.Join(GetStorageRoot(), "sounds")
}

// EnsureStorageDirs creates all 4 unified media subdirectories.
func EnsureStorageDirs() error {
	dirs := []string{
		GetRecordsDir(),
		GetManualDir(),
		GetSilentDir(),
		GetSoundsDir(),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			return err
		}
	}
	return nil
}
