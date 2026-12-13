package web

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/raminfathi/sentrygo/internal/core"
	"github.com/raminfathi/sentrygo/internal/isapi"
	"github.com/raminfathi/sentrygo/internal/media"
	"github.com/raminfathi/sentrygo/internal/notify"
)

type Server struct {
	port      string
	recPath   string
	state     *core.SystemState
	manager   *notify.Manager
	mediaSvc  *media.Service
	presence  *core.PresenceService
	listener  *isapi.Listener
	lightCtrl *isapi.LightController
	soundMon  *core.SoundMonitor
	startTime time.Time
}

func NewServer(
	port string,
	recPath string,
	state *core.SystemState,
	manager *notify.Manager,
	mediaSvc *media.Service,
	presence *core.PresenceService,
	listener *isapi.Listener,
	lightCtrl *isapi.LightController,
	soundMon *core.SoundMonitor,
) *Server {
	if port == "" {
		port = ":8080"
	}
	if recPath == "" {
		recPath = "./archive/records"
	}
	return &Server{
		port:      port,
		recPath:   recPath,
		state:     state,
		manager:   manager,
		mediaSvc:  mediaSvc,
		presence:  presence,
		listener:  listener,
		lightCtrl: lightCtrl,
		soundMon:  soundMon,
		startTime: time.Now(),
	}
}

func (s *Server) Start() {
	mux := http.NewServeMux()

	mux.HandleFunc("/", s.basicAuth(s.handleIndex))
	mux.HandleFunc("/api/health", s.basicAuth(s.handleHealth))
	mux.HandleFunc("/api/status", s.basicAuth(s.handleStatus))
	mux.HandleFunc("/api/stream", s.basicAuth(s.handleStream))
	mux.HandleFunc("/api/action/snapshot", s.basicAuth(s.handleSnapshot))
	mux.HandleFunc("/api/action/record", s.basicAuth(s.handleRecord))
	mux.HandleFunc("/api/alarm/start", s.basicAuth(s.handleAlarmStart))
	mux.HandleFunc("/api/alarm/stop", s.basicAuth(s.handleAlarmStop))
	mux.HandleFunc("/api/light", s.basicAuth(s.handleLight))
	mux.HandleFunc("/api/archive", s.basicAuth(s.handleArchive))
	mux.HandleFunc("/api/settings", s.basicAuth(s.handleSettings))
	mux.HandleFunc("/api/test/sms", s.basicAuth(s.handleTestSMS))
	mux.HandleFunc("/api/test/notify", s.basicAuth(s.handleTestNotify))
	mux.HandleFunc("/api/logs", s.basicAuth(s.handleLogs))
	mux.HandleFunc("/api/restart", s.basicAuth(s.handleRestart))
	mux.HandleFunc("/api/reboot", s.basicAuth(s.handleReboot))

	archiveHandler := http.StripPrefix("/archive/", http.FileServer(http.Dir("archive")))
	mux.HandleFunc("/archive/", s.basicAuth(func(w http.ResponseWriter, r *http.Request) {
		archiveHandler.ServeHTTP(w, r)
	}))

	recordsHandler := http.StripPrefix("/records/", http.FileServer(http.Dir(s.recPath)))
	mux.HandleFunc("/records/", s.basicAuth(func(w http.ResponseWriter, r *http.Request) {
		recordsHandler.ServeHTTP(w, r)
	}))

	log.Printf("🌐 Web Dashboard running at http://localhost%s", s.port)
	if err := http.ListenAndServe(s.port, mux); err != nil {
		log.Fatalf("Web server failed: %v", err)
	}
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	tmpl, err := template.ParseFiles("templates/index.html")
	if err != nil {
		http.Error(w, "Error loading dashboard: "+err.Error(), http.StatusInternalServerError)
		return
	}
	_ = tmpl.Execute(w, nil)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	camConn := s.listener != nil && s.listener.IsConnected()
	tgConn := s.manager.Telegram != nil && s.manager.Telegram.IsConnected()
	baleConn := s.manager.Bale != nil && s.manager.Bale.IsConnected()
	alarmPlaying := s.manager.Alarm != nil && s.manager.Alarm.IsPlaying()

	anyoneHome := false
	var activeDevices []string
	nightEnabled := false
	nightActiveNow := false
	if s.presence != nil {
		nightEnabled = s.presence.IsNightGuardEnabled()
		nightActiveNow = nightEnabled && s.presence.IsNightWindow(time.Now())
		anyoneHome, activeDevices = s.presence.IsAnyoneHome()
	}

	soundActive := false
	soundDB := -90.0
	if s.soundMon != nil {
		soundActive = s.soundMon.IsActive()
		soundDB = s.soundMon.GetCurrentDB()
	}

	diskPath := s.recPath
	if _, err := os.Stat(diskPath); err != nil {
		diskPath = "."
	}
	usedPct, freeGB, totalGB := core.GetDiskUsage(diskPath)
	hostMetrics := core.GetHostMetrics()

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"armed":                s.state.IsArmed(),
		"last_actor":           s.state.GetLastActor(),
		"updated_at":           s.state.GetUpdatedAt().Format("2006-01-02 15:04:05"),
		"camera_connected":     camConn,
		"telegram_connected":   tgConn,
		"bale_connected":       baleConn,
		"alarm_playing":        alarmPlaying,
		"silent_detection":     strings.ToLower(strings.TrimSpace(os.Getenv("SILENT_DETECTION"))) == "true",
		"night_enabled":        nightEnabled,
		"night_active_now":     nightActiveNow,
		"anyone_home":          anyoneHome,
		"home_devices":         activeDevices,
		"sound_monitor_active": soundActive,
		"sound_db":             fmt.Sprintf("%.1f", soundDB),
		"cpu_temp_c":           fmt.Sprintf("%.1f", hostMetrics.CPUTempC),
		"ram_used_percent":     fmt.Sprintf("%.0f", hostMetrics.RAMUsedPct),
		"disk_used_percent":    fmt.Sprintf("%.1f", usedPct),
		"disk_free_gb":         fmt.Sprintf("%.1f", freeGB),
		"disk_total_gb":        fmt.Sprintf("%.1f", totalGB),
		"uptime_seconds":       int64(time.Since(s.startTime).Seconds()),
	})
}

func (s *Server) handleLight(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.lightCtrl == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "کنترلر نور فعال نیست"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	if r.Method == http.MethodGet {
		mode, err := s.lightCtrl.GetMode(ctx)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "success",
			"mode":   mode,
			"label":  isapi.LightModeLabel(mode),
		})
		return
	}

	if r.Method == http.MethodPost {
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.lightCtrl.SetMode(ctx, body.Mode); err != nil {
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": err.Error()})
			return
		}
		label := isapi.LightModeLabel(body.Mode)
		s.manager.BroadcastText(fmt.Sprintf("🔦 نور دوربین از داشبورد وب روی حالت «%s» تنظیم شد.", label))
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "success",
			"mode":    body.Mode,
			"label":   label,
			"message": "حالت نور دوربین به «" + label + "» تغییر یافت",
		})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		source := "داشبورد وب (Admin Panel)"
		if s.state.IsArmed() {
			s.manager.DisarmSystem(source)
		} else {
			s.manager.ArmSystem(source)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"armed":      s.state.IsArmed(),
			"last_actor": s.state.GetLastActor(),
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"armed":      s.state.IsArmed(),
		"last_actor": s.state.GetLastActor(),
	})
}

type flushWriter struct {
	w http.ResponseWriter
	f http.Flusher
}

func (fw *flushWriter) Write(p []byte) (n int, err error) {
	n, err = fw.w.Write(p)
	if fw.f != nil {
		fw.f.Flush()
	}
	return
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	cameraIP := os.Getenv("CAMERA_IP")
	cameraUser := os.Getenv("CAMERA_USER")
	cameraPass := url.QueryEscape(os.Getenv("CAMERA_PASS"))

	channel := "102"
	if r.URL.Query().Get("hq") == "1" {
		channel = "101"
	}
	streamURL := fmt.Sprintf("rtsp://%s:%s@%s:554/Streaming/Channels/%s", cameraUser, cameraPass, cameraIP, channel)

	w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary=ffmpeg")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Connection", "close")

	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	fw := &flushWriter{w: w, f: flusher}

	cmd := exec.CommandContext(r.Context(), "ffmpeg",
		"-hide_banner",
		"-loglevel", "error",
		"-rtsp_transport", "tcp",
		"-rw_timeout", "15000000",
		"-fflags", "nobuffer",
		"-flags", "low_delay",
		"-i", streamURL,
		"-f", "mpjpeg",
		"-q:v", "6",
		"-r", "12",
		"-",
	)
	cmd.Stdout = fw

	if err := cmd.Run(); err != nil && r.Context().Err() == nil {
		log.Printf("Web stream ended: %v", err)
	}
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	fileName := fmt.Sprintf("archive/snap_%s.jpg", time.Now().Format("2006-01-02_15-04-05"))
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.mediaSvc.CaptureSingleToPath(ctx, fileName); err != nil {
		log.Printf("Manual snapshot error: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "خطا در ثبت عکس از دوربین"})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "success",
		"message": "عکس لحظه‌ای با موفقیت در آرشیو ذخیره شد",
		"url":     "/" + fileName,
	})
}

func (s *Server) handleRecord(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")

	dur := 15
	if dStr := r.URL.Query().Get("duration"); dStr != "" {
		if parsed, err := strconv.Atoi(dStr); err == nil && parsed >= 5 && parsed <= 60 {
			dur = parsed
		}
	}

	cameraIP := os.Getenv("CAMERA_IP")
	cameraUser := os.Getenv("CAMERA_USER")
	cameraPass := os.Getenv("CAMERA_PASS")
	fileName := fmt.Sprintf("archive/vid_%s.mp4", time.Now().Format("2006-01-02_15-04-05"))

	go func() {
		if _, err := media.RecordVideoToPath(context.Background(), cameraIP, cameraUser, cameraPass, dur, fileName); err != nil {
			log.Printf("Manual web record failed: %v", err)
		}
	}()

	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "success",
		"message": fmt.Sprintf("ضبط ویدیو %d ثانیه‌ای (با صدا) آغاز شد...", dur),
	})
}

func (s *Server) handleAlarmStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	s.manager.TriggerAlarm("داشبورد وب (Admin Panel)")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "success", "alarm_playing": true, "message": "آژیر روی سیستم فعال شد"})
}

func (s *Server) handleAlarmStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	s.manager.StopAlarm("داشبورد وب (Admin Panel)")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"status": "success", "alarm_playing": false, "message": "آژیر متوقف شد"})
}

type archiveItem struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	RelPath  string `json:"rel_path"`
	Type     string `json:"type"`
	Category string `json:"category"` // manual | silent | sounds | records
	Date     string `json:"date"`
	SizeKB   int64  `json:"size_kb"`
	ModTime  int64  `json:"mod_time"`
}

func (s *Server) handleArchive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodDelete {
		s.handleArchiveDelete(w, r)
		return
	}

	categoryFilter := r.URL.Query().Get("category") // "", "all", "manual", "silent", "sounds", "records"
	dateFilter := strings.TrimSpace(r.URL.Query().Get("date"))

	var items []archiveItem
	cleanRecPath := filepath.Clean(s.recPath)

	if entries, err := os.ReadDir("archive"); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				if categoryFilter != "" && categoryFilter != "all" && categoryFilter != "manual" {
					continue
				}
				info, err := e.Info()
				if err != nil {
					continue
				}
				ftype := detectMediaType(e.Name())
				if ftype == "" {
					continue
				}
				d := info.ModTime().Format("2006-01-02")
				if dateFilter != "" && d != dateFilter {
					continue
				}
				items = append(items, archiveItem{
					Name:     e.Name(),
					URL:      "/archive/" + e.Name(),
					RelPath:  "archive/" + e.Name(),
					Type:     ftype,
					Category: "manual",
					Date:     d,
					SizeKB:   info.Size() / 1024,
					ModTime:  info.ModTime().Unix(),
				})
				continue
			}

			subFull := filepath.Clean(filepath.Join("archive", e.Name()))
			if subFull == cleanRecPath || e.Name() == "records" {
				continue
			}

			// Night loud sounds directory
			if e.Name() == "sounds" {
				if categoryFilter != "" && categoryFilter != "all" && categoryFilter != "sounds" {
					continue
				}
				if subFiles, err := os.ReadDir(subFull); err == nil {
					for _, sf := range subFiles {
						if sf.IsDir() {
							continue
						}
						info, err := sf.Info()
						if err != nil {
							continue
						}
						ftype := detectMediaType(sf.Name())
						if ftype == "" {
							continue
						}
						d := info.ModTime().Format("2006-01-02")
						if dateFilter != "" && d != dateFilter {
							continue
						}
						items = append(items, archiveItem{
							Name:     sf.Name(),
							URL:      "/archive/sounds/" + sf.Name(),
							RelPath:  "archive/sounds/" + sf.Name(),
							Type:     ftype,
							Category: "sounds",
							Date:     d,
							SizeKB:   info.Size() / 1024,
							ModTime:  info.ModTime().Unix(),
						})
					}
				}
				continue
			}

			// Daily Silent Detection folders (YYYY-MM-DD)
			if categoryFilter != "" && categoryFilter != "all" && categoryFilter != "silent" {
				continue
			}
			if dateFilter != "" && e.Name() != dateFilter {
				continue
			}

			if subFiles, err := os.ReadDir(subFull); err == nil {
				for _, sf := range subFiles {
					if sf.IsDir() {
						continue
					}
					info, err := sf.Info()
					if err != nil {
						continue
					}
					ftype := detectMediaType(sf.Name())
					if ftype == "" {
						continue
					}
					items = append(items, archiveItem{
						Name:     sf.Name(),
						URL:      "/archive/" + e.Name() + "/" + sf.Name(),
						RelPath:  "archive/" + e.Name() + "/" + sf.Name(),
						Type:     ftype,
						Category: "silent",
						Date:     e.Name(),
						SizeKB:   info.Size() / 1024,
						ModTime:  info.ModTime().Unix(),
					})
				}
			}
		}
	}

	// 24/7 continuous recordings folder
	if categoryFilter == "" || categoryFilter == "all" || categoryFilter == "records" {
		if recFiles, err := os.ReadDir(s.recPath); err == nil {
			for _, rf := range recFiles {
				if rf.IsDir() {
					continue
				}
				info, err := rf.Info()
				if err != nil {
					continue
				}
				ftype := detectMediaType(rf.Name())
				if ftype == "" {
					continue
				}
				d := info.ModTime().Format("2006-01-02")
				if dateFilter != "" && d != dateFilter {
					continue
				}
				items = append(items, archiveItem{
					Name:     rf.Name(),
					URL:      "/records/" + rf.Name(),
					RelPath:  "records/" + rf.Name(),
					Type:     ftype,
					Category: "records",
					Date:     d,
					SizeKB:   info.Size() / 1024,
					ModTime:  info.ModTime().Unix(),
				})
			}
		}
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].ModTime > items[j].ModTime
	})

	if len(items) > 120 {
		items = items[:120]
	}
	if items == nil {
		items = []archiveItem{}
	}

	_ = json.NewEncoder(w).Encode(items)
}

func (s *Server) handleArchiveDelete(w http.ResponseWriter, r *http.Request) {
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" || strings.Contains(relPath, "..") {
		http.Error(w, `{"status":"error","message":"مسیر نامعتبر"}`, http.StatusBadRequest)
		return
	}

	var fullPath string
	if strings.HasPrefix(relPath, "archive/") {
		fullPath = filepath.Clean(relPath)
	} else if strings.HasPrefix(relPath, "records/") {
		baseName := strings.TrimPrefix(relPath, "records/")
		if strings.Contains(baseName, "/") || strings.Contains(baseName, "\\") {
			http.Error(w, `{"status":"error","message":"مسیر نامعتبر"}`, http.StatusBadRequest)
			return
		}
		fullPath = filepath.Join(s.recPath, baseName)
	} else {
		http.Error(w, `{"status":"error","message":"دسترسی غیرمجاز"}`, http.StatusForbidden)
		return
	}

	if err := os.Remove(fullPath); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "خطا در حذف فایل"})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "فایل با موفقیت حذف شد"})
}

func detectMediaType(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"), strings.HasSuffix(lower, ".png"):
		return "image"
	case strings.HasSuffix(lower, ".mp4"):
		return "video"
	case strings.HasSuffix(lower, ".mkv"):
		return "mkv"
	case strings.HasSuffix(lower, ".mp3"), strings.HasSuffix(lower, ".ogg"), strings.HasSuffix(lower, ".wav"):
		return "audio"
	default:
		return ""
	}
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	keys := []string{
		"CAMERA_IP", "CAMERA_USER", "CAMERA_PASS",
		"RECORDING_PATH", "RETENTION_DAYS", "MIN_FREE_DISK_GB", "SILENT_DETECTION", "ALERT_COOLDOWN_SECONDS",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "TELEGRAM_PROXY",
		"BALE_BOT_TOKEN", "BALE_CHAT_ID",
		"SMS_ACCOUNTS", "SMS_PATTERN_CODE", "SMS_STARTUP_PATTERN",
		"STARTUP_SMS_ENABLED", "STARTUP_BOT_NOTIFY", "STARTUP_MESSAGE",
		"NIGHT_GUARD_ENABLED", "NIGHT_START", "NIGHT_END", "HOME_DEVICE_IPS",
		"NIGHT_CONFIRM_SECONDS", "NIGHT_REQUIRE_CONFIRM",
		"SOUND_DETECT_ENABLED", "SOUND_START", "SOUND_END", "SOUND_THRESHOLD_DB", "SOUND_CLIP_SECONDS",
		"ALARM_SOUND_PATH", "AUTO_ALARM_ON_INTRUSION",
		"DASHBOARD_USER",
	}

	if r.Method == http.MethodGet {
		settings := make(map[string]string, len(keys))
		for _, k := range keys {
			settings[k] = os.Getenv(k)
		}
		_ = json.NewEncoder(w).Encode(settings)
		return
	}

	if r.Method == http.MethodPost {
		var incoming map[string]string
		if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		allowed := make(map[string]bool, len(keys)+1)
		for _, k := range keys {
			allowed[k] = true
		}
		allowed["DASHBOARD_PASS"] = true

		cleanUpdates := make(map[string]string)
		for k, v := range incoming {
			if !allowed[k] {
				continue
			}
			if k == "DASHBOARD_PASS" && strings.TrimSpace(v) == "" {
				continue
			}
			cleanUpdates[k] = v
		}

		if err := core.UpdateEnvFile(cleanUpdates); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "خطا در نوشتن فایل .env: " + err.Error()})
			return
		}

		if s.manager.SMS != nil {
			s.manager.SMS.ReloadFromEnv()
		}

		log.Printf("⚙️ تنظیمات سیستم از داشبورد وب بروزرسانی شد (%d کلید).", len(cleanUpdates))
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "success",
			"message": "تنظیمات با موفقیت در .env ذخیره شد.",
		})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func (s *Server) handleTestSMS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if s.manager.SMS == nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": "سرویس پیامک فعال نیست"})
		return
	}
	if err := s.manager.SMS.SendTestSMS(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "پیامک تست به صف ارسال فرستاده شد"})
}

func (s *Server) handleTestNotify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := s.manager.SendTestNotification(); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "error", "message": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "پیام تست به ربات‌های متصل ارسال شد"})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"logs": core.GetRecentLogs(150),
	})
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "سیستم در حال ذخیره فایل ضبط و راه‌اندازی مجدد است..."})

	go func() {
		log.Println("🔄 درخواست ری‌استارت برنامه از داشبورد وب دریافت شد...")
		if s.manager.Alarm != nil {
			s.manager.Alarm.Stop()
		}
		core.StopContinuousRecording()
		time.Sleep(1 * time.Second)
		os.Exit(1)
	}()
}

func (s *Server) handleReboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	s.manager.BroadcastText("💻 فرمان ری‌استارت کامل کامپیوتر مانجارو از داشبورد وب صادر شد.")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "success", "message": "در حال بستن فایل ضبط و ری‌استارت کامل کامپیوتر مانجارو..."})

	go func() {
		log.Println("💻 درخواست ری‌استارت کامل کامپیوتر از داشبورد وب دریافت شد...")
		if s.manager.Alarm != nil {
			s.manager.Alarm.Stop()
		}
		core.StopContinuousRecording()
		time.Sleep(1 * time.Second)
		if err := core.RebootHost(); err != nil {
			log.Printf("❌ خطا در ری‌استارت سیستم: %v", err)
			s.manager.BroadcastText("❌ خطا در ری‌استارت کامپیوتر: " + err.Error())
		}
	}()
}

func (s *Server) basicAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()

		expectedUser := os.Getenv("DASHBOARD_USER")
		expectedPass := os.Getenv("DASHBOARD_PASS")
		if expectedUser == "" {
			expectedUser = "admin"
		}
		if expectedPass == "" {
			expectedPass = "admin"
		}

		userMatch := subtle.ConstantTimeCompare([]byte(user), []byte(expectedUser)) == 1
		passMatch := subtle.ConstantTimeCompare([]byte(pass), []byte(expectedPass)) == 1

		if !ok || !userMatch || !passMatch {
			w.Header().Set("WWW-Authenticate", `Basic realm="SentryGo Security Dashboard"`)
			http.Error(w, "Unauthorized Access", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	}
}
