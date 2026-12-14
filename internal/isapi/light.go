package isapi

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/icholy/digest"
)

type LightController struct {
	ip       string
	username string
	password string
	client   *http.Client
}

type supplementLightXML struct {
	XMLName xml.Name `xml:"SupplementLight"`
	Mode    string   `xml:"supplementLightMode"`
}

func NewLightController(ip, username, password string) *LightController {
	return &LightController{
		ip:       ip,
		username: username,
		password: password,
		client: &http.Client{
			Transport: &digest.Transport{
				Username: username,
				Password: password,
			},
			Timeout: 8 * time.Second,
		},
	}
}

func LightModeLabel(mode string) string {
	switch mode {
	case "eventIntelligence":
		return "🤖 هوشمند (Smart Hybrid)"
	case "colorVuWhiteLight":
		return "💡 نور سفید (روشن اجباری)"
	case "irLight":
		return "🌙 فقط مادون قرمز (مخفی)"
	case "close":
		return "⚫ خاموش کامل"
	default:
		return mode
	}
}

func (lc *LightController) GetMode(ctx context.Context) (string, error) {
	url := fmt.Sprintf("http://%s/ISAPI/Image/channels/1/supplementLight", lc.ip)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", err
	}
	resp, err := lc.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	var parsed supplementLightXML
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	return strings.TrimSpace(parsed.Mode), nil
}

// setIrcutFilter switches Day/Night sensor between "auto" and "night" so white light can be forced ON even in lit areas.
func (lc *LightController) setIrcutFilter(ctx context.Context, filterType string) {
	payload := fmt.Sprintf(
		`<?xml version="1.0" encoding="UTF-8"?><IrcutFilter version="2.0" xmlns="http://www.hikvision.com/ver20/XMLSchema"><IrcutFilterType>%s</IrcutFilterType></IrcutFilter>`,
		filterType,
	)
	url := fmt.Sprintf("http://%s/ISAPI/Image/channels/1/ircutFilter", lc.ip)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewBufferString(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/xml")
	if resp, err := lc.client.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

// SetMode changes Hikvision DS-2CD1323G2-LIU supplement light mode.
// Valid modes: eventIntelligence, colorVuWhiteLight, irLight, close
func (lc *LightController) SetMode(ctx context.Context, mode string) error {
	switch mode {
	case "eventIntelligence", "colorVuWhiteLight", "irLight", "close":
	default:
		return fmt.Errorf("حالت نور نامعتبر است: %s", mode)
	}

	var payload string
	if mode == "colorVuWhiteLight" {
		// Force Night mode + Manual 100% white LED so the floodlight turns ON immediately even if surroundings are lit
		lc.setIrcutFilter(ctx, "night")
		payload = `<?xml version="1.0" encoding="UTF-8"?><SupplementLight version="2.0" xmlns="http://www.hikvision.com/ver20/XMLSchema"><supplementLightMode>colorVuWhiteLight</supplementLightMode><mixedLightBrightnessRegulatMode>manual</mixedLightBrightnessRegulatMode><whiteLightBrightness>100</whiteLightBrightness><irLightBrightness>100</irLightBrightness></SupplementLight>`
	} else {
		// Return Day/Night sensor and brightness control back to automatic
		lc.setIrcutFilter(ctx, "auto")
		payload = fmt.Sprintf(
			`<?xml version="1.0" encoding="UTF-8"?><SupplementLight version="2.0" xmlns="http://www.hikvision.com/ver20/XMLSchema"><supplementLightMode>%s</supplementLightMode><mixedLightBrightnessRegulatMode>auto</mixedLightBrightnessRegulatMode><whiteLightBrightness>100</whiteLightBrightness><irLightBrightness>100</irLightBrightness></SupplementLight>`,
			mode,
		)
	}

	url := fmt.Sprintf("http://%s/ISAPI/Image/channels/1/supplementLight", lc.ip)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewBufferString(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/xml")

	resp, err := lc.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("دوربین خطای HTTP %d برگرداند: %s", resp.StatusCode, string(b))
	}
	return nil
}
