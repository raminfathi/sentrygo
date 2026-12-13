package isapi

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/raminfathi/sentrygo/internal/core"
	"github.com/raminfathi/sentrygo/internal/media"
	"github.com/raminfathi/sentrygo/internal/notify"
	"github.com/raminfathi/sentrygo/internal/vision"

	"github.com/icholy/digest"
)

type Listener struct {
	ip       string
	username string
	password string
	state    *core.SystemState
	presence *core.PresenceService
	media    *media.Service
	manager  *notify.Manager
	vision   *vision.FaceDetector

	lastTrigger  time.Time
	connected    bool
	offlineSince time.Time
	offlineSent  bool
	mu           sync.RWMutex
}

func NewListener(
	ip, username, password string,
	state *core.SystemState,
	presence *core.PresenceService,
	mediaSvc *media.Service,
	manager *notify.Manager,
	faceDetector *vision.FaceDetector,
) *Listener {
	return &Listener{
		ip:       ip,
		username: username,
		password: password,
		state:    state,
		presence: presence,
		media:    mediaSvc,
		manager:  manager,
		vision:   faceDetector,
	}
}

func (l *Listener) IsConnected() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.connected
}

func (l *Listener) setConnected(status bool) {
	l.mu.Lock()
	wasConnected := l.connected
	l.connected = status

	if status {
		wasOfflineAlerted := l.offlineSent
		l.offlineSince = time.Time{}
		l.offlineSent = false
		l.mu.Unlock()

		if wasOfflineAlerted {
			l.manager.BroadcastText("✅ ارتباط با دوربین مجدداً برقرار شد.")
		}
		return
	}

	if wasConnected || l.offlineSince.IsZero() {
		l.offlineSince = time.Now()
	}
	shouldAlert := !l.offlineSent && time.Since(l.offlineSince) >= 60*time.Second
	if shouldAlert {
		l.offlineSent = true
	}
	l.mu.Unlock()

	if shouldAlert {
		l.manager.BroadcastText("⚠️ هشدار: بیش از ۶۰ ثانیه است که ارتباط با دوربین قطع شده است!")
	}
}

// Start runs a resilient auto-reconnecting ISAPI alert stream loop.
func (l *Listener) Start(ctx context.Context) {
	isapiURL := fmt.Sprintf("http://%s/ISAPI/Event/notification/alertStream", l.ip)

	client := &http.Client{
		Transport: &digest.Transport{
			Username: l.username,
			Password: l.password,
		},
		Timeout: 0, // Persistent event stream
	}

	for {
		select {
		case <-ctx.Done():
			log.Println("Stopping ISAPI listener...")
			return
		default:
		}

		req, err := http.NewRequestWithContext(ctx, "GET", isapiURL, nil)
		if err != nil {
			log.Printf("ISAPI: Failed to create request: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		log.Println("Connecting to Hikvision ISAPI event stream...")
		resp, err := client.Do(req)
		if err != nil {
			l.setConnected(false)
			log.Printf("⚠️ ISAPI connection failed: %v. Retrying in 5s...", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				continue
			}
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			l.setConnected(false)
			log.Printf("⚠️ ISAPI camera returned HTTP %d. Retrying in 5s...", resp.StatusCode)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				continue
			}
		}

		l.setConnected(true)
		log.Println("✅ Connected to Hikvision ISAPI event stream!")

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024) // 1MB buffer to prevent token-too-long crashes

		for scanner.Scan() {
			if ctx.Err() != nil {
				break
			}
			line := scanner.Text()
			if strings.Contains(line, "<targetType>human</targetType>") {
				l.handleHumanDetected(ctx)
			}
		}

		if err := scanner.Err(); err != nil && ctx.Err() == nil {
			log.Printf("⚠️ ISAPI stream interrupted: %v. Reconnecting in 5s...", err)
		}
		resp.Body.Close()
		l.setConnected(false)

		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (l *Listener) handleHumanDetected(ctx context.Context) {
	// 15-second debounce across all modes
	l.mu.Lock()
	if time.Since(l.lastTrigger) < 15*time.Second {
		l.mu.Unlock()
		return
	}
	l.lastTrigger = time.Now()
	l.mu.Unlock()

	log.Println("👁️ Event Triggered: Human detected by camera.")

	// Case 1: System is ARMED -> Full Alert immediately
	if l.state.IsArmed() {
		log.Println("🚨 System is ARMED. Executing full intrusion alert...")
		l.executeFullIntrusionResponse(ctx, "سیستم مسلح (Armed)")
		return
	}

	// Case 2: System is DISARMED, check Night Guard mode (e.g., 00:00 - 06:00)
	if l.presence != nil && l.presence.IsNightGuardEnabled() && l.presence.IsNightWindow(time.Now()) {
		hasDevices := len(l.presence.GetConfiguredIPs()) > 0
		anyoneHome, activeIPs := l.presence.IsAnyoneHome()

		if hasDevices && !anyoneHome {
			// Phones are NOT on home Wi-Fi -> User is away at night -> Immediate Full Alert!
			log.Println("🌙🚨 Night Guard: No home phone detected on Wi-Fi! Triggering full intrusion alert...")
			l.executeFullIntrusionResponse(ctx, "نگهبان شبانه (عدم حضور در خانه)")
			return
		}

		if l.presence.IsNightRequireConfirm() {
			log.Printf("🌙 Night Guard: Motion detected at night (active home IPs: %v). Requesting user confirmation...", activeIPs)
			go func() {
				imgs, err := l.media.CaptureBurst(ctx, 1, 0)
				imgPath := ""
				if err == nil && len(imgs) > 0 {
					imgPath = imgs[0]
				}
				timeoutSec := l.presence.GetNightConfirmSeconds()
				l.manager.RequestNightConfirmation(imgPath, timeoutSec, func() {
					l.executeFullIntrusionResponse(ctx, "نگهبان شبانه (عدم تایید حضور)")
				})
			}()
			return
		}

		log.Printf("🌙 Night Guard: Home phone detected (%v) and manual confirm disabled.", activeIPs)
	}

	// Case 3: DISARMED -> Check Silent Detection
	if strings.ToLower(strings.TrimSpace(os.Getenv("SILENT_DETECTION"))) == "true" {
		log.Println("🕵️ Disarmed + Silent Detection ON -> Capturing silent burst...")
		core.CaptureSilentBurst(l.ip, l.username, l.password)
	} else {
		log.Println("INFO: System is DISARMED and Silent Detection is OFF. Ignored.")
	}
}

func (l *Listener) executeFullIntrusionResponse(ctx context.Context, reason string) {
	// Auto-trigger host speaker siren if enabled
	if strings.ToLower(strings.TrimSpace(os.Getenv("AUTO_ALARM_ON_INTRUSION"))) == "true" {
		l.manager.TriggerAlarm("سیستم خودکار (" + reason + ")")
	}

	// Branch 1: Parallel 2x15s video+audio recording
	go func() {
		for i := 1; i <= 2; i++ {
			if ctx.Err() != nil {
				return
			}
			videoPath, err := media.RecordVideo(l.ip, l.username, l.password, 15)
			if err != nil {
				log.Printf("Failed to record alert video chunk %d: %v", i, err)
				continue
			}
			l.manager.DispatchVideoAlert(videoPath)
		}
	}()

	// Branch 2: Instant photo + Face Detection + SMS + 3 follow-up burst photos
	go func() {
		firstImages, err := l.media.CaptureBurst(ctx, 1, 0)
		if err != nil || len(firstImages) == 0 {
			log.Printf("Failed to capture initial snapshot: %v", err)
			return
		}

		faceLabel := "🚶 حرکت انسان تشخیص داده شد"
		if l.vision != nil && l.vision.ContainsFace(firstImages[0]) {
			log.Println("AI: Face detected INSTANTLY!")
			faceLabel = "👤 چهره انسان شناسایی شد!"
		}

		caption := fmt.Sprintf("🚨 فوری: %s\n📌 منبع: %s\n🕒 زمان: %s",
			faceLabel, reason, time.Now().Format("2006-01-02 15:04:05"))

		if l.manager.SMS != nil {
			smsMsg := fmt.Sprintf("🚨 هشدار SentryGo (%s)\n%s\nساعت: %s",
				reason, faceLabel, time.Now().Format("15:04:05"))
			l.manager.SMS.SendAlertSMS(smsMsg)
		}

		// Send first photo (respects cooldown)
		l.manager.DispatchPhotoAlert(firstImages, caption, false)

		// Capture 3 additional burst photos and send (bypasses cooldown so they are NEVER dropped!)
		go func() {
			moreImages, err := l.media.CaptureBurst(ctx, 3, 700*time.Millisecond)
			if err == nil && len(moreImages) > 0 {
				moreCaption := fmt.Sprintf("📸 تصاویر تکمیلی (%s)\n🕒 زمان: %s",
					reason, time.Now().Format("2006-01-02 15:04:05"))
				l.manager.DispatchPhotoAlert(moreImages, moreCaption, true)
			}
		}()
	}()
}
