package config

import (
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type SMSAccount struct {
	APIKey      string
	TargetPhone string
	Sender      string
}

type Config struct {
	WebPort       string
	DashboardUser string
	DashboardPass string

	TelegramBotToken string
	TelegramChatIDs  []int64
	TelegramProxy    string

	CameraIP   string
	CameraUser string
	CameraPass string

	BaleBotToken string
	BaleChatIDs  []int64

	RecordingPath   string
	RetentionDays   int
	SilentDetection bool

	SMSAccounts       []SMSAccount
	SMSPatternCode    string
	SMSStartupPattern string

	AlertCooldownSeconds int

	// Startup notifications
	StartupSMSEnabled bool
	StartupBotNotify  bool
	StartupMessage    string

	// Night Guard & Home Presence
	NightGuardEnabled   bool
	NightStart          string
	NightEnd            string
	HomeDeviceIPs       []string
	NightConfirmSeconds int
	NightRequireConfirm bool

	// Alarm (Manjaro speaker)
	AlarmSoundPath       string
	AutoAlarmOnIntrusion bool
}

func Load() *Config {
	if err := godotenv.Load(); err != nil {
		log.Println("Warning: No .env file found. Using environment variables.")
	}

	return &Config{
		WebPort:       getEnvDefault("WEB_PORT", ":8080"),
		DashboardUser: getEnvDefault("DASHBOARD_USER", "admin"),
		DashboardPass: getEnvDefault("DASHBOARD_PASS", "admin"),

		TelegramBotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
		TelegramChatIDs:  ParseChatIDs(os.Getenv("TELEGRAM_CHAT_ID")),
		TelegramProxy:    os.Getenv("TELEGRAM_PROXY"),

		CameraIP:   os.Getenv("CAMERA_IP"),
		CameraUser: os.Getenv("CAMERA_USER"),
		CameraPass: os.Getenv("CAMERA_PASS"),

		BaleBotToken: os.Getenv("BALE_BOT_TOKEN"),
		BaleChatIDs:  ParseChatIDs(os.Getenv("BALE_CHAT_ID")),

		SMSAccounts:       ParseSMS(os.Getenv("SMS_ACCOUNTS")),
		SMSPatternCode:    os.Getenv("SMS_PATTERN_CODE"),
		SMSStartupPattern: os.Getenv("SMS_STARTUP_PATTERN"),

		RecordingPath:   getEnvDefault("RECORDING_PATH", "./archive/records"),
		RetentionDays:   parseIntDefault(os.Getenv("RETENTION_DAYS"), 10),
		SilentDetection: parseBoolDefault(os.Getenv("SILENT_DETECTION"), true),

		AlertCooldownSeconds: parseIntDefault(os.Getenv("ALERT_COOLDOWN_SECONDS"), 60),

		StartupSMSEnabled: parseBoolDefault(os.Getenv("STARTUP_SMS_ENABLED"), true),
		StartupBotNotify:  parseBoolDefault(os.Getenv("STARTUP_BOT_NOTIFY"), true),
		StartupMessage:    getEnvDefault("STARTUP_MESSAGE", "✅ سیستم امنیتی SentryGo با موفقیت روشن شد و در حال پایش است."),

		NightGuardEnabled:   parseBoolDefault(os.Getenv("NIGHT_GUARD_ENABLED"), false),
		NightStart:          getEnvDefault("NIGHT_START", "00:00"),
		NightEnd:            getEnvDefault("NIGHT_END", "06:00"),
		HomeDeviceIPs:       ParseCSV(os.Getenv("HOME_DEVICE_IPS")),
		NightConfirmSeconds: parseIntDefault(os.Getenv("NIGHT_CONFIRM_SECONDS"), 45),
		NightRequireConfirm: parseBoolDefault(os.Getenv("NIGHT_REQUIRE_CONFIRM"), true),

		AlarmSoundPath:       getEnvDefault("ALARM_SOUND_PATH", "assets/alarm.mp3"),
		AutoAlarmOnIntrusion: parseBoolDefault(os.Getenv("AUTO_ALARM_ON_INTRUSION"), false),
	}
}

func getEnvDefault(key, def string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return def
	}
	return val
}

func parseIntDefault(val string, def int) int {
	val = strings.TrimSpace(val)
	if val == "" {
		return def
	}
	n, err := strconv.Atoi(val)
	if err != nil {
		return def
	}
	return n
}

func parseBoolDefault(val string, def bool) bool {
	val = strings.ToLower(strings.TrimSpace(val))
	if val == "" {
		return def
	}
	return val == "true" || val == "1" || val == "yes"
}

func ParseCSV(val string) []string {
	var items []string
	for _, p := range strings.Split(val, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			items = append(items, p)
		}
	}
	return items
}

func ParseChatIDs(val string) []int64 {
	var ids []int64
	for _, p := range strings.Split(val, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if id, err := strconv.ParseInt(p, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func ParseSMS(val string) []SMSAccount {
	var accounts []SMSAccount
	for _, p := range strings.Split(val, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// Format: apiKey:phone:sender
		parts := strings.Split(p, ":")
		if len(parts) == 3 {
			apiKey := strings.TrimSpace(parts[0])
			phone := strings.TrimSpace(parts[1])
			sender := strings.TrimSpace(parts[2])
			if apiKey != "" && phone != "" {
				accounts = append(accounts, SMSAccount{
					APIKey:      apiKey,
					TargetPhone: phone,
					Sender:      sender,
				})
			}
		}
	}
	return accounts
}
