package notify

import (
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/raminfathi/sentrygo/internal/core"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type photoJob struct {
	paths   []string
	caption string
}

type TelegramService struct {
	bot         *tgbotapi.BotAPI
	chatIDs     []int64
	mu          sync.RWMutex
	queue       chan photoJob
	isConnected bool
}

func NewTelegramService(token, proxyURL string, chatIDs []int64) *TelegramService {
	svc := &TelegramService{
		chatIDs: chatIDs,
		queue:   make(chan photoJob, 50),
	}
	if strings.TrimSpace(token) != "" {
		go svc.connectLoop(token, proxyURL)
	}
	return svc
}

func (t *TelegramService) IsConnected() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.isConnected && t.bot != nil
}

func (t *TelegramService) isAuthorized(id int64) bool {
	for _, authID := range t.chatIDs {
		if id == authID {
			return true
		}
	}
	return false
}

func buildHTTPClient(proxyURL string) *http.Client {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 65 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	}

	if strings.TrimSpace(proxyURL) != "" {
		parsedURL, err := url.Parse(strings.TrimSpace(proxyURL))
		if err != nil {
			log.Printf("⚠️ Invalid TELEGRAM_PROXY URL (%s): %v", proxyURL, err)
		} else {
			transport.Proxy = http.ProxyURL(parsedURL)
		}
	}

	return &http.Client{
		Transport: transport,
		Timeout:   75 * time.Second, // Prevents infinite hang while still allowing 60s long-polling
	}
}

func (t *TelegramService) connectLoop(token, proxyURL string) {
	client := buildHTTPClient(proxyURL)

	for {
		bot, err := tgbotapi.NewBotAPIWithClient(token, tgbotapi.APIEndpoint, client)
		if err == nil {
			log.Printf("✅ Authorized on Telegram account: @%s", bot.Self.UserName)
			t.mu.Lock()
			t.bot = bot
			t.isConnected = true
			t.mu.Unlock()

			go t.startWorker()
			t.SendControlMenu()
			return
		}
		log.Printf("⚠️ Telegram connection/proxy failed (%v), retrying in 10s...", err)
		time.Sleep(10 * time.Second)
	}
}

func (t *TelegramService) QueuePhotos(imagePaths []string, caption string) {
	if len(imagePaths) == 0 {
		return
	}
	job := photoJob{
		paths:   append([]string(nil), imagePaths...),
		caption: caption,
	}
	select {
	case t.queue <- job:
	default:
		log.Println("⚠️ Telegram alert queue is full; dropping oldest-style overflow job.")
	}
}

func (t *TelegramService) startWorker() {
	for job := range t.queue {
		t.deliverJobPerChat(job)
	}
}

func (t *TelegramService) deliverJobPerChat(job photoJob) {
	if !t.IsConnected() || len(job.paths) == 0 {
		return
	}

	alertKeyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🎥 دریافت فیلم لحظه‌ای", "status"),
			tgbotapi.NewInlineKeyboardButtonData("🔊 پخش آژیر خطر", "play_alarm"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع آژیر", "stop_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("🟢 غیرفعال کردن", "disarm"),
		),
	)

	// Send independently to each chatID with max 3 attempts so one bad chat never blocks or spams others
	for _, chatID := range t.chatIDs {
		for attempt := 1; attempt <= 3; attempt++ {
			err := t.sendPhotosToChat(chatID, job.paths, job.caption, alertKeyboard)
			if err == nil {
				break
			}
			if strings.Contains(err.Error(), "no such file") {
				break
			}
			log.Printf("Telegram send attempt %d/3 failed for chat %d: %v", attempt, chatID, err)
			time.Sleep(5 * time.Second)
		}
	}
}

func (t *TelegramService) sendPhotosToChat(chatID int64, imagePaths []string, caption string, keyboard tgbotapi.InlineKeyboardMarkup) error {
	t.mu.RLock()
	bot := t.bot
	t.mu.RUnlock()
	if bot == nil {
		return fmt.Errorf("telegram not connected")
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

func (t *TelegramService) SendVideoAlert(videoPath string) error {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("telegram not connected")
	}

	var lastErr error
	for _, chatID := range t.chatIDs {
		video := tgbotapi.NewVideo(chatID, tgbotapi.FilePath(videoPath))
		video.Caption = fmt.Sprintf("🎥 ویدیو هشدار ورود غیرمجاز (با صدا)\n🕒 زمان: %s", time.Now().Format("2006-01-02 15:04:05"))
		if _, err := bot.Send(video); err != nil {
			lastErr = err
		}
	}
	return lastErr
}

func (t *TelegramService) SendVideoToUser(chatID int64, videoPath string, isManual bool) error {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
	if !connected || bot == nil {
		return fmt.Errorf("telegram not connected")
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

func (t *TelegramService) SendText(text string) {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	for _, chatID := range t.chatIDs {
		msg := tgbotapi.NewMessage(chatID, text)
		if _, err := bot.Send(msg); err != nil {
			log.Printf("Telegram SendText failed for %d: %v", chatID, err)
		}
	}
}

func (t *TelegramService) SendAlarmAlert(text string) {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع کردن آژیر", "stop_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("🎥 دریافت فیلم زنده", "status"),
		),
	)

	for _, chatID := range t.chatIDs {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ReplyMarkup = kb
		_, _ = bot.Send(msg)
	}
}

func (t *TelegramService) SendNightCheck(imagePath, caption string) {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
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

	for _, chatID := range t.chatIDs {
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

func (t *TelegramService) SendControlMenu() {
	t.mu.RLock()
	bot := t.bot
	connected := t.isConnected
	t.mu.RUnlock()
	if !connected || bot == nil {
		return
	}

	keyboard := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔴 فعال کردن (Arm)", "arm"),
			tgbotapi.NewInlineKeyboardButtonData("🟢 غیرفعال کردن (Disarm)", "disarm"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❓ وضعیت سیستم", "check_state"),
			tgbotapi.NewInlineKeyboardButtonData("🎥 فیلم زنده (۱۵ ثانیه)", "status"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔊 پخش آژیر", "play_alarm"),
			tgbotapi.NewInlineKeyboardButtonData("🔇 قطع آژیر", "stop_alarm"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⚙️ تنظیمات سریع (پیام شروع / بی‌صدا)", "quick_settings"),
		),
	)

	for _, chatID := range t.chatIDs {
		msg := tgbotapi.NewMessage(chatID, "🛡 <b>کنترل پنل SentryGo</b>\nفرمان مورد نظر را انتخاب کنید:")
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = keyboard
		_, _ = bot.Send(msg)
	}
}

func (t *TelegramService) sendQuickSettingsMenu(chatID int64) {
	t.mu.RLock()
	bot := t.bot
	t.mu.RUnlock()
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
	)

	msg := tgbotapi.NewMessage(chatID, "⚙️ <b>تنظیمات سریع</b>\nبرای تغییر هر گزینه کلیک کنید.\nبرای تغییر متن پیام شروع به کار دستور زیر را بفرستید:\n<code>/setstartupmsg متن دلخواه شما</code>")
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = kb
	_, _ = bot.Send(msg)
}

func (t *TelegramService) StartListening(manager *Manager, onDemand func(chatID int64)) {
	for {
		if t.IsConnected() {
			break
		}
		time.Sleep(2 * time.Second)
	}

	t.mu.RLock()
	bot := t.bot
	t.mu.RUnlock()

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := bot.GetUpdatesChan(u)

	for update := range updates {
		if update.CallbackQuery != nil {
			if update.CallbackQuery.Message == nil || !t.isAuthorized(update.CallbackQuery.Message.Chat.ID) {
				continue
			}

			chatID := update.CallbackQuery.Message.Chat.ID
			cbID := update.CallbackQuery.ID
			data := update.CallbackQuery.Data

			userName := strings.TrimSpace(update.CallbackQuery.From.FirstName + " " + update.CallbackQuery.From.LastName)
			if userName == "" {
				userName = "کاربر تلگرام"
			}
			actor := userName + " (تلگرام)"

			// Handle callbacks in goroutines so slow replies never freeze the update loop
			go func() {
				cbText := "انجام شد"
				switch data {
				case "arm":
					manager.ArmSystem(actor)
					cbText = "سیستم مسلح شد 🔴"
				case "disarm":
					manager.DisarmSystem(actor)
					cbText = "سیستم غیرفعال شد 🟢"
				case "check_state":
					statusTxt := "🟢 غیرفعال (Disarmed)"
					if manager.State.IsArmed() {
						statusTxt = "🔴 فعال (Armed)"
					}
					alarmTxt := "خاموش"
					if manager.Alarm != nil && manager.Alarm.IsPlaying() {
						alarmTxt = "🔊 در حال پخش!"
					}
					actorName := html.EscapeString(manager.State.GetLastActor())
					msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("📊 <b>وضعیت سیستم:</b> %s\n🔊 <b>آژیر:</b> %s\n👤 <b>آخرین تغییر:</b> %s", statusTxt, alarmTxt, actorName))
					msg.ParseMode = "HTML"
					_, _ = bot.Send(msg)
					cbText = "وضعیت ارسال شد"
				case "status":
					cbText = "در حال ضبط ویدیو ۱۵ ثانیه‌ای..."
					go onDemand(chatID)
				case "play_alarm":
					manager.TriggerAlarm(actor)
					cbText = "آژیر فعال شد 🔊"
				case "stop_alarm":
					manager.StopAlarm(actor)
					cbText = "آژیر متوقف شد 🔇"
				case "quick_settings":
					t.sendQuickSettingsMenu(chatID)
					cbText = "منوی تنظیمات باز شد"
				case "toggle_startup_sms":
					manager.ToggleStartupSMS(actor)
					t.sendQuickSettingsMenu(chatID)
					cbText = "تغییر انجام شد"
				case "toggle_startup_bot":
					manager.ToggleStartupBot(actor)
					t.sendQuickSettingsMenu(chatID)
					cbText = "تغییر انجام شد"
				case "toggle_silent":
					manager.ToggleSilentDetection(actor)
					t.sendQuickSettingsMenu(chatID)
					cbText = "تغییر انجام شد"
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
			if !t.isAuthorized(update.Message.Chat.ID) {
				continue
			}

			chatID := update.Message.Chat.ID
			text := strings.TrimSpace(update.Message.Text)
			lowerText := strings.ToLower(text)

			if update.Message.IsCommand() {
				switch update.Message.Command() {
				case "start", "menu":
					go t.SendControlMenu()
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
				go t.SendControlMenu()
			}
		}
	}
}
