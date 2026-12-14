package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/raminfathi/sentrygo/internal/config"
	"github.com/raminfathi/sentrygo/internal/core"
	"github.com/raminfathi/sentrygo/internal/isapi"
	"github.com/raminfathi/sentrygo/internal/media"
	"github.com/raminfathi/sentrygo/internal/notify"
	"github.com/raminfathi/sentrygo/internal/vision"
	"github.com/raminfathi/sentrygo/internal/web"
)

func main() {
	core.SetupLogger()
	log.Println("🛡 Starting SentryGo Security System...")
	bootTime := time.Now()

	// Check if there was a previous power outage before starting heartbeat
	outageReport := core.CheckLastOutage()
	if outageReport != "" {
		log.Println(outageReport)
	}

	cfg := config.Load()
	if err := core.EnsureStorageDirs(); err != nil {
		log.Printf("⚠️ خطا در ساخت پوشه‌های ذخیره‌سازی: %v", err)
	}
	storageRoot := core.GetStorageRoot()
	recordsDir := core.GetRecordsDir()
	log.Printf("📁 مسیر یکپارچه ذخیره‌سازی کل آرشیو: %s", storageRoot)
	encodedPass := url.QueryEscape(cfg.CameraPass)
	rtspMainURL := fmt.Sprintf("rtsp://%s:%s@%s:554/Streaming/Channels/101", cfg.CameraUser, encodedPass, cfg.CameraIP)
	rtspSubURL := fmt.Sprintf("rtsp://%s:%s@%s:554/Streaming/Channels/102", cfg.CameraUser, encodedPass, cfg.CameraIP)

	// Start 24/7 continuous recording (with AAC audio)
	core.StartContinuousRecording(rtspMainURL, recordsDir)

	// Persistent system state & host services
	systemState := core.NewSystemState()
	alarmService := core.NewAlarmService(cfg.AlarmSoundPath)
	presenceService := core.NewPresenceService()
	lightController := isapi.NewLightController(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass)

	faceDetector, err := vision.NewFaceDetector("cascade/facefinder")
	if err != nil {
		log.Printf("⚠️ Face Detector failed to load (%v). Continuing without face verification.", err)
	}

	var telegramService *notify.TelegramService
	if cfg.TelegramBotToken != "" {
		telegramService = notify.NewTelegramService(cfg.TelegramBotToken, cfg.TelegramProxy, cfg.TelegramChatIDs)
	} else {
		log.Println("INFO: Telegram bot token not provided.")
	}

	var baleService *notify.BaleService
	if cfg.BaleBotToken != "" {
		baleService = notify.NewBaleService(cfg.BaleBotToken, cfg.BaleChatIDs)
	} else {
		log.Println("INFO: Bale bot token not provided.")
	}

	smsService := notify.NewSMSService(cfg.SMSAccounts, 3*time.Minute)

	alertCooldown := time.Duration(cfg.AlertCooldownSeconds) * time.Second
	notifyManager := notify.NewManager(
		systemState,
		alarmService,
		telegramService,
		baleService,
		smsService,
		alertCooldown,
	)

	// Start auto-cleanup + emergency disk quota protection (notifies Telegram/Bale if disk gets low)
	core.StartAutoCleanup(storageRoot, cfg.RetentionDays, func(msg string) {
		notifyManager.BroadcastText(msg)
	})

	// Send startup notifications (includes power outage duration if any)
	notifyManager.SendStartupNotifications(outageReport)

	mediaService := media.NewService(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass)

	listener := isapi.NewListener(
		cfg.CameraIP,
		cfg.CameraUser,
		cfg.CameraPass,
		systemState,
		presenceService,
		mediaService,
		notifyManager,
		faceDetector,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start heartbeat & Wi-Fi presence monitor
	core.StartHeartbeat(ctx)
	presenceService.StartMonitor(ctx)

	// Ultra-lightweight Night Loud Sound Monitor (uses Sub-Stream audio-only during night hours)
	soundMonitor := core.NewSoundMonitor(rtspSubURL, func(db float64, clipPath string) {
		snapPath := ""
		snapCtx, snapCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer snapCancel()
		if imgs, err := mediaService.CaptureBurst(snapCtx, 1, 0); err == nil && len(imgs) > 0 {
			snapPath = imgs[0]
		}
		caption := fmt.Sprintf("🔊 صدای شدید شبانه تشخیص داده شد!\n📊 شدت صدا: %.1f dB\n🕒 زمان: %s",
			db, time.Now().Format("2006-01-02 15:04:05"))
		notifyManager.DispatchSoundAlert(clipPath, snapPath, caption)
	})
	soundMonitor.Start(ctx)

	// Shared Bot Actions (SysInfo, Light, Restart, Reboot)
	buildSysInfo := func() string {
		statusTxt := "🟢 غیرفعال (Disarmed)"
		if systemState.IsArmed() {
			statusTxt = "🔴 فعال (Armed)"
		}
		camTxt := "❌ قطع"
		if listener.IsConnected() {
			camTxt = "✅ متصل"
		}
		alarmTxt := "خاموش"
		if alarmService.IsPlaying() {
			alarmTxt = "🔊 در حال پخش!"
		}
		homeTxt := "نامشخص / تنظیم‌نشده"
		if len(presenceService.GetConfiguredIPs()) > 0 {
			if ok, ips := presenceService.IsAnyoneHome(); ok {
				homeTxt = "✅ در خانه (" + strings.Join(ips, ", ") + ")"
			} else {
				homeTxt = "🚗 خارج از خانه"
			}
		}
		soundTxt := "خاموش (خارج از بازه شب)"
		if soundMonitor.IsActive() {
			soundTxt = fmt.Sprintf("👂 فعال (سطح فعلی: %.1f dB)", soundMonitor.GetCurrentDB())
		}

		diskPath := cfg.RecordingPath
		if _, err := os.Stat(diskPath); err != nil {
			diskPath = "."
		}
		usedPct, freeGB, totalGB := core.GetDiskUsage(diskPath)
		hm := core.GetHostMetrics()

		uptime := time.Since(bootTime).Round(time.Minute)
		hostLine := ""
		if hm.RAMTotalMB > 0 {
			hostLine = fmt.Sprintf("\n🌡 دمای CPU: %.1f°C\n🧠 رم مصرفی: %.0f%% (%d/%d MB)", hm.CPUTempC, hm.RAMUsedPct, hm.RAMUsedMB, hm.RAMTotalMB)
		}

		return fmt.Sprintf(
			"🖥 گزارش سلامت سیستم SentryGo\n\n"+
				"🛡 دزدگیر: %s\n"+
				"👤 آخرین تغییر: %s\n"+
				"📷 دوربین ISAPI: %s\n"+
				"🔊 آژیر سیستم: %s\n"+
				"🏠 حضور در خانه: %s\n"+
				"👂 پایش صدای شب: %s\n"+
				"💾 فضای دیسک: %.1f GB آزاد از %.1f GB (%.1f%% پر)%s\n"+
				"⏱ آپتایم برنامه: %s",
			statusTxt, systemState.GetLastActor(), camTxt, alarmTxt, homeTxt, soundTxt, freeGB, totalGB, usedPct, hostLine, uptime,
		)
	}

	getLightLabel := func() string {
		lCtx, lCancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer lCancel()
		mode, err := lightController.GetMode(lCtx)
		if err != nil {
			return "خطا در خواندن (" + err.Error() + ")"
		}
		return isapi.LightModeLabel(mode)
	}

	setLightMode := func(mode string) (string, error) {
		lCtx, lCancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer lCancel()
		if err := lightController.SetMode(lCtx, mode); err != nil {
			return "", err
		}
		return isapi.LightModeLabel(mode), nil
	}

	restartApp := func() {
		alarmService.Stop()
		core.StopContinuousRecording()
		time.Sleep(1 * time.Second)
		os.Exit(1)
	}

	rebootHost := func() error {
		alarmService.Stop()
		core.StopContinuousRecording()
		time.Sleep(1 * time.Second)
		return core.RebootHost()
	}

	if telegramService != nil {
		tgActions := notify.BotActions{
			OnDemandSnap: func(chatID int64) {
				sCtx, sCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer sCancel()
				if imgs, err := mediaService.CaptureBurst(sCtx, 1, 0); err == nil && len(imgs) > 0 {
					defer os.Remove(imgs[0])
					_ = telegramService.SendPhotoToUser(chatID, imgs[0], "📸 عکس فوری دوربین\n🕒 "+time.Now().Format("15:04:05"))
				}
			},
			OnDemandVideo: func(chatID int64) {
				videoPath, err := media.RecordVideo(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass, 15)
				if err != nil {
					log.Println("Error recording Telegram on-demand video:", err)
					return
				}
				defer os.Remove(videoPath)
				_ = telegramService.SendVideoToUser(chatID, videoPath, true)
			},
			OnSysInfo:      buildSysInfo,
			OnGetLightMode: getLightLabel,
			OnSetLightMode: setLightMode,
			OnRestartApp:   restartApp,
			OnRebootHost:   rebootHost,
		}
		go telegramService.StartListening(notifyManager, tgActions)
	}

	if baleService != nil {
		baleActions := notify.BotActions{
			OnDemandSnap: func(chatID int64) {
				sCtx, sCancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer sCancel()
				if imgs, err := mediaService.CaptureBurst(sCtx, 1, 0); err == nil && len(imgs) > 0 {
					defer os.Remove(imgs[0])
					_ = baleService.SendPhotoToUser(chatID, imgs[0], "📸 عکس فوری دوربین\n🕒 "+time.Now().Format("15:04:05"))
				}
			},
			OnDemandVideo: func(chatID int64) {
				videoPath, err := media.RecordVideo(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass, 15)
				if err != nil {
					log.Println("Error recording Bale on-demand video:", err)
					return
				}
				defer os.Remove(videoPath)
				_ = baleService.SendVideoToUser(chatID, videoPath, true)
			},
			OnSysInfo:      buildSysInfo,
			OnGetLightMode: getLightLabel,
			OnSetLightMode: setLightMode,
			OnRestartApp:   restartApp,
			OnRebootHost:   rebootHost,
		}
		go baleService.StartListening(notifyManager, baleActions)
	}

	webServer := web.NewServer(
		cfg.WebPort,
		cfg.RecordingPath,
		systemState,
		notifyManager,
		mediaService,
		presenceService,
		listener,
		lightController,
		soundMonitor,
	)

	go webServer.Start()
	go listener.Start(ctx)

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Println("🛑 Shutting down SentryGo gracefully...")
	cancel()
	alarmService.Stop()
	core.StopContinuousRecording()
	time.Sleep(500 * time.Millisecond)
	log.Println("👋 SentryGo stopped cleanly.")
}
