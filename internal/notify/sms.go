package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/raminfathi/sentrygo/internal/config"
)

type SMSService struct {
	accounts []config.SMSAccount
	cooldown time.Duration
	lastSent time.Time
	client   *http.Client
	mu       sync.Mutex
}

func NewSMSService(accounts []config.SMSAccount, cooldown time.Duration) *SMSService {
	if cooldown < 30*time.Second {
		cooldown = 3 * time.Minute
	}
	return &SMSService{
		accounts: accounts,
		cooldown: cooldown,
		client:   &http.Client{Timeout: 12 * time.Second},
	}
}

// ReloadFromEnv refreshes SMS accounts after settings are updated via the web dashboard.
func (s *SMSService) ReloadFromEnv() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts = config.ParseSMS(os.Getenv("SMS_ACCOUNTS"))
}

func (s *SMSService) HasAccounts() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.accounts) > 0
}

// SendAlertSMS sends an intrusion alert SMS respecting cooldown.
func (s *SMSService) SendAlertSMS(message string) bool {
	s.mu.Lock()
	if len(s.accounts) == 0 {
		s.mu.Unlock()
		return false
	}
	if time.Since(s.lastSent) < s.cooldown {
		s.mu.Unlock()
		log.Printf("SMS throttled: cooldown (%v) is active.", s.cooldown)
		return false
	}
	s.lastSent = time.Now()
	accounts := make([]config.SMSAccount, len(s.accounts))
	copy(accounts, s.accounts)
	s.mu.Unlock()

	patternCode := strings.TrimSpace(os.Getenv("SMS_PATTERN_CODE"))
	for _, acc := range accounts {
		go s.deliverWithFallback(acc, patternCode, message)
	}
	return true
}

// SendStartupSMS sends startup SMS only if STARTUP_SMS_ENABLED is not false.
func (s *SMSService) SendStartupSMS() {
	enabled := strings.ToLower(strings.TrimSpace(os.Getenv("STARTUP_SMS_ENABLED")))
	if enabled == "false" || enabled == "0" {
		log.Println("Startup SMS is disabled by configuration.")
		return
	}

	s.mu.Lock()
	accounts := make([]config.SMSAccount, len(s.accounts))
	copy(accounts, s.accounts)
	s.mu.Unlock()

	if len(accounts) == 0 {
		return
	}

	startupMsg := strings.TrimSpace(os.Getenv("STARTUP_MESSAGE"))
	if startupMsg == "" {
		startupMsg = "✅ تست: سیستم امنیتی SentryGo با موفقیت روشن شد."
	}
	startupPattern := strings.TrimSpace(os.Getenv("SMS_STARTUP_PATTERN"))

	log.Println("Sending startup SMS...")
	for _, acc := range accounts {
		go s.deliverWithFallback(acc, startupPattern, startupMsg)
	}
}

// SendTestSMS bypasses cooldown and sends a test SMS synchronously to verify configuration.
func (s *SMSService) SendTestSMS() error {
	s.ReloadFromEnv()
	s.mu.Lock()
	accounts := make([]config.SMSAccount, len(s.accounts))
	copy(accounts, s.accounts)
	s.mu.Unlock()

	if len(accounts) == 0 {
		return fmt.Errorf("هیچ حساب پیامکی در تنظیمات ثبت نشده است")
	}

	startupPattern := strings.TrimSpace(os.Getenv("SMS_STARTUP_PATTERN"))
	msg := "✅ پیامک تست از پنل SentryGo در ساعت " + time.Now().Format("15:04:05")

	for _, acc := range accounts {
		go s.deliverWithFallback(acc, startupPattern, msg)
	}
	return nil
}

func (s *SMSService) deliverWithFallback(account config.SMSAccount, patternCode, message string) {
	if patternCode != "" && patternCode != "YOUR_PATTERN_CODE" && !strings.HasPrefix(patternCode, "pattern_code") {
		if s.trySendPattern(account, patternCode) {
			return
		}
		log.Printf("SMS Pattern failed for %s. Falling back to standard SMS...", account.TargetPhone)
	}
	s.trySendStandard(account, message)
}

func (s *SMSService) trySendPattern(account config.SMSAccount, patternCode string) bool {
	if patternCode == "" {
		return false
	}

	apiURL := "https://api.iranpayamak.com/ws/v1/sms/pattern"
	payload := map[string]interface{}{
		"code":          patternCode,
		"recipient":     account.TargetPhone,
		"line_number":   account.Sender,
		"number_format": "english",
		"attributes": map[string]string{
			"time": time.Now().Format("15:04:05"),
		},
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return false
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return false
	}
	req.Header.Set("Api-Key", account.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("Pattern SMS network error (%s): %v", account.TargetPhone, err)
		return false
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		log.Printf("Pattern SMS HTTP %d (%s): %s", resp.StatusCode, account.TargetPhone, string(bodyBytes))
		return false
	}

	log.Printf("SMS (PATTERN) sent successfully to %s! Response: %s", account.TargetPhone, string(bodyBytes))
	return true
}

func (s *SMSService) trySendStandard(account config.SMSAccount, message string) {
	apiURL := "https://api.iranpayamak.com/ws/v1/sms/simple"

	alertText := strings.TrimSpace(message)
	if alertText == "" {
		alertText = "🚨 هشدار SentryGo\nیک شخص در دوربین مشاهده شد!\nساعت: " + time.Now().Format("15:04:05")
	}

	payload := map[string]interface{}{
		"text":          alertText,
		"line_number":   account.Sender,
		"recipients":    []string{account.TargetPhone},
		"number_format": "english",
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return
	}
	req.Header.Set("Api-Key", account.APIKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("Standard SMS network error (%s): %v", account.TargetPhone, err)
		return
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		log.Printf("Standard SMS sent successfully to %s! Response: %s", account.TargetPhone, string(bodyBytes))
	} else {
		log.Printf("Standard SMS FAILED to %s. Status: %d, Response: %s", account.TargetPhone, resp.StatusCode, string(bodyBytes))
	}
}
