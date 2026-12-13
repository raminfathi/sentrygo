package main

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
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

	cfg := config.Load()

	// Build main RTSP URL (with URL-encoded password)
	encodedPass := url.QueryEscape(cfg.CameraPass)
	rtspURL := fmt.Sprintf("rtsp://%s:%s@%s:554/Streaming/Channels/101",
		cfg.CameraUser,
		encodedPass,
		cfg.CameraIP,
	)

	// Start 24/7 continuous recording (with AAC audio) and full auto-cleanup
	core.StartContinuousRecording(rtspURL, cfg.RecordingPath)
	core.StartAutoCleanup(cfg.RecordingPath, "archive", cfg.RetentionDays)

	// Persistent system state (preserves Armed/Disarmed across restarts/power cuts)
	systemState := core.NewSystemState()

	// Manjaro host audio alarm & Home Presence (Night Guard)
	alarmService := core.NewAlarmService(cfg.AlarmSoundPath)
	presenceService := core.NewPresenceService()

	// AI Face Detector
	faceDetector, err := vision.NewFaceDetector("cascade/facefinder")
	if err != nil {
		log.Printf("⚠️ Face Detector failed to load (%v). Continuing without face verification.", err)
	}

	// Notification Services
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

	// Send startup SMS / Bot messages if enabled
	notifyManager.SendStartupNotifications()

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

	// Start Wi-Fi Home Presence monitor
	presenceService.StartMonitor(ctx)

	// On-demand 15-second video+audio clip handlers for Telegram & Bale
	onDemandTelegram := func(chatID int64) {
		log.Printf("Telegram on-demand video requested by ChatID: %d", chatID)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Println("Recovered in onDemandTelegram:", r)
				}
			}()
			videoPath, err := media.RecordVideo(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass, 15)
			if err != nil {
				log.Println("Error recording on-demand video:", err)
				return
			}
			defer os.Remove(videoPath)
			if telegramService != nil {
				_ = telegramService.SendVideoToUser(chatID, videoPath, true)
			}
		}()
	}

	onDemandBale := func(chatID int64) {
		log.Printf("Bale on-demand video requested by ChatID: %d", chatID)
		go func() {
			defer func() {
				if r := recover(); r != nil {
					log.Println("Recovered in onDemandBale:", r)
				}
			}()
			videoPath, err := media.RecordVideo(cfg.CameraIP, cfg.CameraUser, cfg.CameraPass, 15)
			if err != nil {
				log.Println("Error recording on-demand video:", err)
				return
			}
			defer os.Remove(videoPath)
			if baleService != nil {
				_ = baleService.SendVideoToUser(chatID, videoPath, true)
			}
		}()
	}

	if telegramService != nil {
		go telegramService.StartListening(notifyManager, onDemandTelegram)
	}
	if baleService != nil {
		go baleService.StartListening(notifyManager, onDemandBale)
	}

	// Web Dashboard Server
	webServer := web.NewServer(
		cfg.WebPort,
		cfg.RecordingPath,
		systemState,
		notifyManager,
		mediaService,
		presenceService,
		listener,
	)

	go webServer.Start()
	go listener.Start(ctx)

	// Wait for shutdown signal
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
