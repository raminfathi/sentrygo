package notify

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/raminfathi/sentrygo/internal/core"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type BaleService struct {
	bot         *tgbotapi.BotAPI
	chatIDs     []int64
	mu          sync.RWMutex
	queue       chan photoJob
	isConnected bool
}

func NewBaleService(token string, chatIDs []int64) *BaleService {
	svc := &BaleService{
		chatIDs: chatIDs,
		queue:   make(chan photoJob, 50),
	}
	if strings.TrimSpace(token) != "" {
		go svc.connectLoop(token)
	}
	return svc
}

func (b *BaleService) IsConnected() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.isConnected && b.bot != nil
}

func (b *BaleService) isAuthorized(id int64) bool {
	for _, authID := range b.chatIDs {
		if id == authID {
			return true
		}
	}
	return false
}

func (b *BaleService) connectLoop(token string) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   15 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 65 * time.Second,
		},
		Timeout: 75 * time.Second,
	}
	baleEndpoint := "https://tapi.bale.ai/bot%s/%s"

	for {
		bot, err := tgbotapi.NewBotAPIWithClient(token, baleEndpoint, client)
		if err == nil {
			log.Printf("✅ Authorized on Bale account: @%s", bot.Self.UserName)
			b.mu.Lock()
			b.bot = bot
			b.isConnected = true
			b.mu.Unlock()

			go b.startWorker()
			b.SendControlMenu()
			return
		}
		log.Printf("⚠️ Bale connection failed (%v), retrying in 10s...", err)
		time.Sleep(10 * time.Second)
	}
}

func (b *BaleService) QueuePhotos(imagePaths []string, caption string) {
	if len(imagePaths) == 0 {
		return
	}
	job := photoJob{
		paths:   append([]string(nil), imagePaths...),
		caption: caption,
	}
	select {
	case b.queue <- job:
	default:
		log.Println("⚠️ Bale alert queue is full.")
	}
}

func (b *BaleService) startWorker() {
	for job := range b.queue {
		b.deliverJobPerChat(job)
	}
}

func (b *BaleService) deliverJobPerChat(job photoJob) {
	if !b.IsConnected() || len(job.paths) == 0 {
		return
	}

	alertKeyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📸 عکس فوری", "snap_now"),
			tgbotapi.NewInlineKeyboardButtonData("🎥 فیلم لحظه‌ای", "status"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔊 پخش آژیر", "play_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع آژیر", "stop_alarm"),
		),
	)

	for _, chatID := range b.chatIDs {
		for attempt := 1; attempt <= 3; attempt++ {
			err := b.sendPhotosToChat(chatID, job.paths, job.caption, alertKeyboard)
			if err == nil {
				break
			}
			if strings.Contains(err.Error(), "no such file") {
				break
			}
			log.Printf("Bale send attempt %d/3 failed for chat %d: %v", attempt, chatID, err)
			time.Sleep(5 * time.Second)
		}
	}
}

func (b *BaleService) sendPhotosToChat(chatID int64, imagePaths []string, caption string, keyboard tgbotapi.InlineKeyboardMarkup) error {
	b.mu.RLock()
	bot := b.bot
	b.mu.RUnlock()
	if bot == nil {
		return fmt.Errorf("bale not connected")
	}

	if len(imagePaths) == 1 {
		photo := tgbotapi.NewPhoto(chatID, tgbotapi.FilePath(imagePaths[0]))
		photo.Caption = caption
		photo.ReplyMarkup = keyboard
		_, err := bot.Send(photo)
		return err
	}

	var mediaGroup []interface{}
	for i, path := range imagePaths {
		p := tgbotapi.NewInputMediaPhoto(tgbotapi.FilePath(path))
		if i == 0 {
			p.Caption = caption
		}
		mediaGroup = append(mediaGroup, p)
	}

	msg := tgbotapi.MediaGroupConfig{ChatID: chatID, Media: mediaGroup}
	if _, err := bot.SendMediaGroup(msg); err != nil {
		return err
	}

	actionMsg := tgbotapi.NewMessage(chatID, "فرمان عملیاتی برای تصاویر بالا:")
	actionMsg.ReplyMarkup = keyboard
	_, _ = bot.Send(actionMsg)
	return nil
}

func (b *BaleService) SendPhotoToUser(chatID int64, photoPath, caption string) error {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("bale not connected")
	}
	photo := tgbotapi.NewPhoto(chatID, tgbotapi.FilePath(photoPath))
	photo.Caption = caption
	_, err := bot.Send(photo)
	return err
}

func (b *BaleService) SendAudioAlert(audioPath, caption string) error {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("bale not connected")
	}

	var lastErr error
	for _, chatID := range b.chatIDs {
		audio := tgbotapi.NewAudio(chatID, tgbotapi.FilePath(audioPath))
		audio.Caption = caption
		if _, err := bot.Send(audio); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

func (b *BaleService) SendVideoAlert(videoPath string) error {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("bale not connected")
	}

	var lastErr error
	for _, chatID := range b.chatIDs {
		video := tgbotapi.NewVideo(chatID, tgbotapi.FilePath(videoPath))
		video.Caption = fmt.Sprintf("🎥 ویدیو هشدار ورود غیرمجاز (با صدا)\n🕒 زمان: %s", time.Now().Format("2006-01-02 15:04:05"))
		if _, err := bot.Send(video); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

func (b *BaleService) SendVideoToUser(chatID int64, videoPath string, isManual bool) error {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("bale not connected")
	}

	video := tgbotapi.NewVideo(chatID, tgbotapi.FilePath(videoPath))
	if isManual {
		video.Caption = "🎥 ویدیوی درخواستی لحظه‌ای دوربین (با صدا)\n🕒 " + time.Now().Format("15:04:05")
	} else {
		video.Caption = "🚨 فوری: شخص رویت شد!\n🕒 زمان: " + time.Now().Format("15:04:05")
	}

	_, err := bot.Send(video)
	return err
}

func (b *BaleService) SendMessage(text string) {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	for _, chatID := range b.chatIDs {
		msg := tgbotapi.NewMessage(chatID, text)
		_, _ = bot.Send(msg)
	}
}

func (b *BaleService) SendAlarmAlert(text string) {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع کردن آژیر", "stop_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("📸 عکس فوری", "snap_now"),
		),
	)

	for _, chatID := range b.chatIDs {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ReplyMarkup = kb
		_, _ = bot.Send(msg)
	}
}

func (b *BaleService) SendNightCheck(imagePath, caption string) {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("✅ بله، خودم هستم (لغو)", "night_confirm_home"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🚨 خیر! هشدار کامل بده", "night_confirm_intruder"),
		),
	)

	for _, chatID := range b.chatIDs {
		if imagePath != "" {
			photo := tgbotapi.NewPhoto(chatID, tgbotapi.FilePath(imagePath))
			photo.Caption = caption
			photo.ReplyMarkup = kb
			if _, err := bot.Send(photo); err == nil {
				continue
			}
		}
		msg := tgbotapi.NewMessage(chatID, caption)
		msg.ReplyMarkup = kb
		_, _ = bot.Send(msg)
	}
}

func (b *BaleService) SendControlMenu() {
	b.mu.RLock()
	bot := b.bot
	connected := b.isConnected
	b.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔴 فعال کردن (Arm)", "arm"),
			tgbotapi.NewInlineKeyboardButtonData("🟢 غیرفعال کردن (Disarm)", "disarm"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📸 عکس فوری", "snap_now"),
			tgbotapi.NewInlineKeyboardButtonData("🎥 فیلم ۱۵ ثانیه‌ای", "status"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔦 کنترل نور دوربین", "light_menu"),
			tgbotapi.NewInlineKeyboardButtonData("🖥 وضعیت سرور", "sysinfo"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔊 پخش آژیر", "play_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع آژیر", "stop_alarm"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⚙️ تنظیمات سریع و ری‌استارت", "quick_settings"),
		),
	)

	for _, chatID := range b.chatIDs {
		msg := tgbotapi.NewMessage(chatID, "🛡 کنترل پنل SentryGo (بله)\nفرمان مورد نظر را انتخاب کنید:")
		msg.ReplyMarkup = keyboard
		_, _ = bot.Send(msg)
	}
}

func (b *BaleService) sendLightMenu(chatID int64, currentMode string) {
	b.mu.RLock()
	bot := b.bot
	b.mu.RUnlock()
	if bot == nil {
		return
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🤖 هوشمند (Smart)", "light_smart"),
			tgbotapi.NewInlineKeyboardButtonData("💡 نور سفید (رنگی)", "light_white"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🌙 فقط مادون قرمز", "light_ir"),
			tgbotapi.NewInlineKeyboardButtonData("⚫ خاموش کامل", "light_off"),
		),
	)

	msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("🔦 کنترل نور دوربین\nحالت فعلی: %s\nحالت دلخواه را انتخاب کنید:", currentMode))
	msg.ReplyMarkup = kb
	_, _ = bot.Send(msg)
}

func (b *BaleService) sendQuickSettingsMenu(chatID int64) {
	b.mu.RLock()
	bot := b.bot
	b.mu.RUnlock()
	if bot == nil {
		return
	}

	smsOn := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_SMS_ENABLED"))) != "false"
	botOn := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_BOT_NOTIFY"))) != "false"
	silentOn := strings.ToLower(strings.TrimSpace(os.Getenv("SILENT_DETECTION"))) == "true"

	badge := func(v bool) string {
		if v {
			return "✅"
		}
		return "❌"
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("%s پیامک شروع به کار", badge(smsOn)), "toggle_startup_sms"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("%s پیام ربات شروع به کار", badge(botOn)), "toggle_startup_bot"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(fmt.Sprintf("%s تشخیص بی‌صدا (Silent)", badge(silentOn)), "toggle_silent"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔄 ری‌استارت برنامه", "restart_app"),
			tgbotapi.NewInlineKeyboardButtonData("💻 ری‌استارت کامپیوتر", "reboot_pc"),
		),
	)

	msg := tgbotapi.NewMessage(chatID, "⚙️ تنظیمات سریع و مدیریت سیستم\nبرای تغییر متن پیام شروع به کار بفرستید:\n/setstartupmsg متن دلخواه شما")
	msg.ReplyMarkup = kb
	_, _ = bot.Send(msg)
}

func (b *BaleService) StartListening(manager *Manager, actions BotActions) {
	for {
		if b.IsConnected() {
			break
		}
		time.Sleep(2 * time.Second)
	}

	b.mu.RLock()
	bot := b.bot
	b.mu.RUnlock()

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := bot.GetUpdatesChan(u)

	for update := range updates {
		if update.CallbackQuery != nil {
			if update.CallbackQuery.Message == nil || !b.isAuthorized(update.CallbackQuery.Message.Chat.ID) {
				continue
			}

			chatID := update.CallbackQuery.Message.Chat.ID
			cbID := update.CallbackQuery.ID
			data := update.CallbackQuery.Data

			userName := strings.TrimSpace(update.CallbackQuery.From.FirstName + " " + update.CallbackQuery.From.LastName)
			if userName == "" {
				userName = "کاربر بله"
			}
			actor := userName + " (بله)"

			go func() {
				cbText := "انجام شد"
				switch data {
				case "arm":
					manager.ArmSystem(actor)
					cbText = "سیستم مسلح شد 🔴"
				case "disarm":
					manager.DisarmSystem(actor)
					cbText = "سیستم غیرفعال شد 🟢"
				case "snap_now":
					cbText = "در حال دریافت عکس فوری..."
					if actions.OnDemandSnap != nil {
						go actions.OnDemandSnap(chatID)
					}
				case "status":
					cbText = "در حال ضبط ویدیو ۱۵ ثانیه‌ای..."
					if actions.OnDemandVideo != nil {
						go actions.OnDemandVideo(chatID)
					}
				case "sysinfo", "check_state":
					cbText = "گزارش ارسال شد"
					if actions.OnSysInfo != nil {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, actions.OnSysInfo()))
					}
				case "light_menu":
					cur := "نامشخص"
					if actions.OnGetLightMode != nil {
						cur = actions.OnGetLightMode()
					}
					b.sendLightMenu(chatID, cur)
					cbText = "منوی نور باز شد"
				case "light_smart", "light_white", "light_ir", "light_off":
					modeMap := map[string]string{
						"light_smart": "eventIntelligence",
						"light_white": "colorVuWhiteLight",
						"light_ir":    "irLight",
						"light_off":   "close",
					}
					if actions.OnSetLightMode != nil {
						label, err := actions.OnSetLightMode(modeMap[data])
						if err != nil {
							_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ خطا در تغییر نور دوربین: "+err.Error()))
							cbText = "خطا"
						} else {
							manager.BroadcastText(fmt.Sprintf("🔦 نور دوربین توسط %s روی حالت «%s» تنظیم شد.", actor, label))
							cbText = "نور تغییر کرد"
						}
					}
				case "play_alarm":
					manager.TriggerAlarm(actor)
					cbText = "آژیر فعال شد 🔊"
				case "stop_alarm":
					manager.StopAlarm(actor)
					cbText = "آژیر متوقف شد 🔇"
				case "quick_settings":
					b.sendQuickSettingsMenu(chatID)
					cbText = "منوی تنظیمات باز شد"
				case "toggle_startup_sms":
					manager.ToggleStartupSMS(actor)
					b.sendQuickSettingsMenu(chatID)
				case "toggle_startup_bot":
					manager.ToggleStartupBot(actor)
					b.sendQuickSettingsMenu(chatID)
				case "toggle_silent":
					manager.ToggleSilentDetection(actor)
					b.sendQuickSettingsMenu(chatID)
				case "restart_app":
					kb := tgbotapi.NewInlineKeyboardMarkup(
						tgbotapi.NewInlineKeyboardRow(
							tgbotapi.NewInlineKeyboardButtonData("✅ بله، ری‌استارت برنامه", "confirm_restart_app"),
							tgbotapi.NewInlineKeyboardButtonData("❌ انصراف", "cancel_action"),
						),
					)
					m := tgbotapi.NewMessage(chatID, "⚠️ آیا از ری‌استارت کردن برنامه SentryGo مطمئن هستید؟")
					m.ReplyMarkup = kb
					_, _ = bot.Send(m)
					cbText = "منتظر تایید"
				case "confirm_restart_app":
					cbText = "در حال ری‌استارت برنامه..."
					manager.BroadcastText(fmt.Sprintf("🔄 برنامه SentryGo توسط %s در حال ری‌استارت شدن است...", actor))
					if actions.OnRestartApp != nil {
						go actions.OnRestartApp()
					}
				case "reboot_pc":
					kb := tgbotapi.NewInlineKeyboardMarkup(
						tgbotapi.NewInlineKeyboardRow(
							tgbotapi.NewInlineKeyboardButtonData("✅ بله، ری‌استارت کامپیوتر", "confirm_reboot_pc"),
							tgbotapi.NewInlineKeyboardButtonData("❌ انصراف", "cancel_action"),
						),
					)
					m := tgbotapi.NewMessage(chatID, "⚠️ هشدار: آیا از ری‌استارت کامل کامپیوتر مانجارو مطمئن هستید؟")
					m.ReplyMarkup = kb
					_, _ = bot.Send(m)
					cbText = "منتظر تایید"
				case "confirm_reboot_pc":
					cbText = "فرمان ری‌استارت کامپیوتر صادر شد"
					manager.BroadcastText(fmt.Sprintf("💻 کامپیوتر مانجارو توسط %s در حال ری‌استارت شدن است...", actor))
					if actions.OnRebootHost != nil {
						go func() {
							if err := actions.OnRebootHost(); err != nil {
								_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ خطا در ری‌استارت کامپیوتر: "+err.Error()))
							}
						}()
					}
				case "cancel_action":
					_, _ = bot.Send(tgbotapi.NewMessage(chatID, "عملیات لغو شد."))
					cbText = "لغو شد"
				case "night_confirm_home":
					manager.ConfirmNightHome(actor)
					cbText = "تایید حضور ثبت شد ✅"
				case "night_confirm_intruder":
					manager.ConfirmNightIntruder(actor)
					cbText = "هشدار کامل فعال شد 🚨"
				}
				_, _ = bot.Request(tgbotapi.NewCallback(cbID, cbText))
			}()
			continue
		}

		if update.Message != nil {
			if !b.isAuthorized(update.Message.Chat.ID) {
				continue
			}

			chatID := update.Message.Chat.ID
			text := strings.TrimSpace(update.Message.Text)
			lowerText := strings.ToLower(text)

			if update.Message.IsCommand() {
				switch update.Message.Command() {
				case "start", "menu":
					go b.SendControlMenu()
				case "sysinfo":
					if actions.OnSysInfo != nil {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, actions.OnSysInfo()))
					}
				case "setpattern":
					code := strings.TrimSpace(update.Message.CommandArguments())
					if code == "" {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ لطفاً کد پترن را وارد کنید. مثال:\n/setpattern k3j5g7f9"))
						continue
					}
					if err := core.UpdateEnvKey("SMS_PATTERN_CODE", code); err != nil {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ خطا در ذخیره: "+err.Error()))
					} else {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("✅ کد پترن پیامک به %s تغییر یافت.", code)))
					}
				case "setstartupmsg":
					newMsg := strings.TrimSpace(update.Message.CommandArguments())
					if newMsg == "" {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ لطفاً متن جدید را بنویسید. مثال:\n/setstartupmsg دوربین منزل روشن شد."))
						continue
					}
					if err := core.UpdateEnvKey("STARTUP_MESSAGE", newMsg); err != nil {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, "❌ خطا در ذخیره: "+err.Error()))
					} else {
						_, _ = bot.Send(tgbotapi.NewMessage(chatID, "✅ متن پیام شروع به کار با موفقیت تغییر یافت:\n"+newMsg))
					}
				}
				continue
			}

			if lowerText == "منو" || lowerText == "menu" {
				go b.SendControlMenu()
			}
		}
	}
}
