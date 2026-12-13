package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type heartbeatData struct {
	LastAlive time.Time `json:"last_alive"`
}

const heartbeatFile = "data/heartbeat.json"

// CheckLastOutage returns a Persian summary if the system was offline for more than 3 minutes before starting up.
func CheckLastOutage() string {
	raw, err := os.ReadFile(heartbeatFile)
	if err != nil {
		return ""
	}
	var hb heartbeatData
	if err := json.Unmarshal(raw, &hb); err != nil || hb.LastAlive.IsZero() {
		return ""
	}

	downtime := time.Since(hb.LastAlive)
	if downtime < 3*time.Minute {
		return ""
	}

	mins := int(downtime.Minutes())
	hours := mins / 60
	remMins := mins % 60

	durText := fmt.Sprintf("%d دقیقه", mins)
	if hours > 0 {
		durText = fmt.Sprintf("%d ساعت و %d دقیقه", hours, remMins)
	}

	return fmt.Sprintf("⚡ گزارش خاموشی قبلی: سیستم از %s تا %s خاموش بوده است (مدت قطعی: %s).",
		hb.LastAlive.Format("2006-01-02 15:04"),
		time.Now().Format("15:04"),
		durText,
	)
}

// StartHeartbeat writes the current timestamp every 60s to track power outages accurately.
func StartHeartbeat(ctx context.Context) {
	writeNow := func() {
		_ = os.MkdirAll(filepath.Dir(heartbeatFile), 0755)
		data, _ := json.Marshal(heartbeatData{LastAlive: time.Now()})
		_ = os.WriteFile(heartbeatFile, data, 0644)
	}

	writeNow()
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				writeNow()
				return
			case <-ticker.C:
				writeNow()
			}
		}
	}()
}
