package notify

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/raminfathi/sentrygo/internal/core"
)

// BotActions bridges bot buttons/commands to system actions without circular imports.
type BotActions struct {
	OnDemandVideo  func(chatID int64)
	OnDemandSnap   func(chatID int64)
	OnSysInfo      func() string
	OnSetLightMode func(mode string) (string, error)
	OnGetLightMode func() string
	OnRestartApp   func()
	OnRebootHost   func() error
}

type Manager struct {
	State    *core.SystemState
	Alarm    *core.AlarmService
	Telegram *TelegramService
	Bale     *BaleService
	SMS      *SMSService

	cooldown  time.Duration
	lastAlert time.Time
	mu        sync.Mutex

	nightMu       sync.Mutex
	nightPending  bool
	nightCancel   context.CancelFunc
	nightEscalate func()
}

func NewManager(
	state *core.SystemState,
	alarm *core.AlarmService,
	tg *TelegramService,
	bale *BaleService,
	sms *SMSService,
	cooldown time.Duration,
) *Manager {
	if cooldown <= 0 {
		cooldown = 60 * time.Second
	}
	return &Manager{
		State:    state,
		Alarm:    alarm,
		Telegram: tg,
		Bale:     bale,
		SMS:      sms,
		cooldown: cooldown,
	}
}

func (m *Manager) BroadcastText(text string) {
	if m.Telegram != nil {
		go m.Telegram.SendText(text)
	}
	if m.Bale != nil {
		go m.Bale.SendMessage(text)
	}
}

// SendStartupNotifications respects STARTUP_BOT_NOTIFY and STARTUP_SMS_ENABLED, and appends power-outage info if any.
func (m *Manager) SendStartupNotifications(outageReport string) {
	botEnabled := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_BOT_NOTIFY")))
	if botEnabled != "false" && botEnabled != "0" {
		msg := strings.TrimSpace(os.Getenv("STARTUP_MESSAGE"))
		if msg == "" {
			msg = "✅ سیستم امنیتی SentryGo با موفقیت روشن شد و در حال پایش است."
		}
		if outageReport != "" {
			msg += "\n\n" + outageReport
		}
		go func() {
			for i := 0; i < 15; i++ {
				tgReady := m.Telegram == nil || m.Telegram.IsConnected()
				baleReady := m.Bale == nil || m.Bale.IsConnected()
				if tgReady && baleReady {
					break
				}
				time.Sleep(1 * time.Second)
			}
			m.BroadcastText(msg)
		}()
	} else {
		log.Println("Startup Bot notification is disabled by configuration.")
	}

	if m.SMS != nil {
		m.SMS.SendStartupSMS()
	}
}

func (m *Manager) ArmSystem(actor string) {
	m.State.Arm(actor)
	m.BroadcastText(fmt.Sprintf("🔴 سیستم امنیتی توسط %s فعال (Armed) شد.", actor))
}

func (m *Manager) DisarmSystem(actor string) {
	m.State.Disarm(actor)
	if m.Alarm != nil && m.Alarm.IsPlaying() {
		m.Alarm.Stop()
	}
	m.cancelNightPending()
	m.BroadcastText(fmt.Sprintf("🟢 سیستم امنیتی توسط %s غیرفعال (Disarmed) شد.", actor))
}

func (m *Manager) TriggerAlarm(actor string) {
	if m.Alarm != nil {
		m.Alarm.Start()
	}
	msg := fmt.Sprintf("🔊 آژیر خطر روی سیستم توسط %s فعال شد!", actor)
	if m.Telegram != nil {
		go m.Telegram.SendAlarmAlert(msg)
	}
	if m.Bale != nil {
		go m.Bale.SendAlarmAlert(msg)
	}
}

func (m *Manager) StopAlarm(actor string) {
	if m.Alarm != nil {
		m.Alarm.Stop()
	}
	m.BroadcastText(fmt.Sprintf("🔇 آژیر خطر توسط %s متوقف شد.", actor))
}

func (m *Manager) ToggleStartupSMS(actor string) bool {
	cur := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_SMS_ENABLED")))
	newVal := cur == "false" || cur == "0"
	_ = core.UpdateEnvKey("STARTUP_SMS_ENABLED", fmt.Sprintf("%v", newVal))

	stateTxt := "غیرفعال ❌"
	if newVal {
		stateTxt = "فعال ✅"
	}
	m.BroadcastText(fmt.Sprintf("⚙️ پیامک هنگام روشن شدن سیستم توسط %s %s شد.", actor, stateTxt))
	return newVal
}

func (m *Manager) ToggleStartupBot(actor string) bool {
	cur := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_BOT_NOTIFY")))
	newVal := cur == "false" || cur == "0"
	_ = core.UpdateEnvKey("STARTUP_BOT_NOTIFY", fmt.Sprintf("%v", newVal))

	stateTxt := "غیرفعال ❌"
	if newVal {
		stateTxt = "فعال ✅"
	}
	m.BroadcastText(fmt.Sprintf("⚙️ اعلان ربات هنگام روشن شدن سیستم توسط %s %s شد.", actor, stateTxt))
	return newVal
}

func (m *Manager) ToggleSilentDetection(actor string) bool {
	cur := strings.ToLower(strings.TrimSpace(os.Getenv("SILENT_DETECTION")))
	newVal := !(cur == "true" || cur == "1")
	_ = core.UpdateEnvKey("SILENT_DETECTION", fmt.Sprintf("%v", newVal))

	stateTxt := "غیرفعال ❌"
	if newVal {
		stateTxt = "فعال ✅"
	}
	m.BroadcastText(fmt.Sprintf("🕵️ تشخیص بی‌صدا (Silent Detection) توسط %s %s شد.", actor, stateTxt))
	return newVal
}

func (m *Manager) DispatchPhotoAlert(imagePaths []string, caption string, bypassCooldown bool) {
	if len(imagePaths) == 0 {
		return
	}

	if !bypassCooldown {
		m.mu.Lock()
		if time.Since(m.lastAlert) < m.cooldown {
			m.mu.Unlock()
			log.Printf("Photo alert skipped (cooldown %v active).", m.cooldown)
			for _, p := range imagePaths {
				_ = os.Remove(p)
			}
			return
		}
		m.lastAlert = time.Now()
		m.mu.Unlock()
	}

	if m.Telegram != nil {
		m.Telegram.QueuePhotos(imagePaths, caption)
	}
	if m.Bale != nil {
		m.Bale.QueuePhotos(imagePaths, caption)
	}

	filesCopy := append([]string(nil), imagePaths...)
	time.AfterFunc(10*time.Minute, func() {
		for _, p := range filesCopy {
			_ = os.Remove(p)
		}
	})
}

func (m *Manager) DispatchVideoAlert(videoPath string) {
	if videoPath == "" {
		return
	}
	go func() {
		defer os.Remove(videoPath)

		var wg sync.WaitGroup
		if m.Telegram != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := m.Telegram.SendVideoAlert(videoPath); err != nil {
					log.Printf("Failed to send video alert to Telegram: %v", err)
				}
			}()
		}
		if m.Bale != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := m.Bale.SendVideoAlert(videoPath); err != nil {
					log.Printf("Failed to send video alert to Bale: %v", err)
				}
			}()
		}
		wg.Wait()
	}()
}

// DispatchSoundAlert sends a recorded night loud-sound MP3 (and optional snapshot) to Telegram & Bale.
// Note: audioPath is kept in archive/sounds/; only temp photoPath is deleted after sending.
func (m *Manager) DispatchSoundAlert(audioPath, photoPath, caption string) {
	go func() {
		var wg sync.WaitGroup
		if m.Telegram != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = m.Telegram.SendAudioAlert(audioPath, caption)
				if photoPath != "" {
					m.Telegram.QueuePhotos([]string{photoPath}, "📸 تصویر لحظه ثبت صدای شدید شبانه")
				}
			}()
		}
		if m.Bale != nil {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = m.Bale.SendAudioAlert(audioPath, caption)
				if photoPath != "" {
					m.Bale.QueuePhotos([]string{photoPath}, "📸 تصویر لحظه ثبت صدای شدید شبانه")
				}
			}()
		}
		wg.Wait()

		if photoPath != "" {
			time.AfterFunc(5*time.Minute, func() {
				_ = os.Remove(photoPath)
			})
		}
	}()
}

func (m *Manager) RequestNightConfirmation(imagePath string, timeoutSec int, onEscalate func()) {
	m.nightMu.Lock()
	if m.nightPending {
		m.nightMu.Unlock()
		log.Println("Night confirmation already pending; ignoring duplicate trigger.")
		_ = os.Remove(imagePath)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	m.nightPending = true
	m.nightCancel = cancel
	m.nightEscalate = onEscalate
	m.nightMu.Unlock()

	caption := fmt.Sprintf("🌙 نگهبان شبانه: حرکتی در ساعت %s تشخیص داده شد.\nآیا خودتان در خانه هستید؟\n⏳ در صورت عدم پاسخ تا %d ثانیه، هشدار کامل فعال می‌شود!",
		time.Now().Format("15:04:05"), timeoutSec)

	if m.Telegram != nil {
		go m.Telegram.SendNightCheck(imagePath, caption)
	}
	if m.Bale != nil {
		go m.Bale.SendNightCheck(imagePath, caption)
	}

	time.AfterFunc(5*time.Minute, func() {
		_ = os.Remove(imagePath)
	})

	go func() {
		<-ctx.Done()

		m.nightMu.Lock()
		stillPending := m.nightPending
		escalateFn := m.nightEscalate
		m.nightPending = false
		m.nightCancel = nil
		m.nightEscalate = nil
		m.nightMu.Unlock()

		if stillPending && ctx.Err() == context.DeadlineExceeded {
			log.Println("⏰ Night confirmation timed out! Escalating to FULL ALERT.")
			m.BroadcastText("⏰ عدم پاسخ به تایید سنجی شبانه! فعال‌سازی هشدار کامل و ضبط ویدیو...")
			if escalateFn != nil {
				go escalateFn()
			}
		}
	}()
}

func (m *Manager) ConfirmNightHome(actor string) {
	if !m.cancelNightPending() {
		return
	}
	log.Printf("✅ Night Guard dismissed by %s (user confirmed at home).", actor)
	m.BroadcastText(fmt.Sprintf("✅ حضور در خانه توسط %s تایید شد. هشدار شبانه لغو گردید.", actor))
}

func (m *Manager) ConfirmNightIntruder(actor string) {
	m.nightMu.Lock()
	if !m.nightPending {
		m.nightMu.Unlock()
		return
	}
	cancel := m.nightCancel
	escalateFn := m.nightEscalate
	m.nightPending = false
	m.nightCancel = nil
	m.nightEscalate = nil
	m.nightMu.Unlock()

	if cancel != nil {
		cancel()
	}

	log.Printf("🚨 Intrusion confirmed manually by %s during Night Guard!", actor)
	m.BroadcastText(fmt.Sprintf("🚨 ورود غیرمجاز توسط %s تایید شد! فعال‌سازی هشدار کامل...", actor))
	if escalateFn != nil {
		go escalateFn()
	}
}

func (m *Manager) cancelNightPending() bool {
	m.nightMu.Lock()
	defer m.nightMu.Unlock()
	if !m.nightPending {
		return false
	}
	cancel := m.nightCancel
	m.nightPending = false
	m.nightCancel = nil
	m.nightEscalate = nil
	if cancel != nil {
		cancel()
	}
	return true
}

func (m *Manager) SendTestNotification() error {
	sent := false
	msg := fmt.Sprintf("🔔 پیام تست اتصال از داشبورد SentryGo\n🕒 ساعت: %s", time.Now().Format("15:04:05"))
	if m.Telegram != nil && m.Telegram.IsConnected() {
		go m.Telegram.SendText(msg)
		sent = true
	}
	if m.Bale != nil && m.Bale.IsConnected() {
		go m.Bale.SendMessage(msg)
		sent = true
	}
	if !sent {
		return fmt.Errorf("هیچ‌کدام از ربات‌های تلگرام یا بله در حال حاضر متصل نیستند")
	}
	return nil
}
