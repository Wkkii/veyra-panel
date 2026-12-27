package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Webhook notifications: one optional URL the operator controls (a chat bot
// bridge, an uptime pusher, anything that accepts a JSON POST). Empty means
// off, which is the default — nothing leaves the panel until the operator
// fills it in on the settings page.
//
// Payload: {"event": "...", "message": "...", "time": "RFC3339"}.
// Messages carry names and counts only, never credentials, tokens or
// subscription links.

const settingWebhookURL = "notify.webhook_url"

// notifySuppress is the shortest gap between two notifications with the same
// event and key. A node flapping every minute would otherwise turn the
// webhook into a second outage.
const notifySuppress = 30 * time.Minute

// WebhookURL is the configured notification target, "" when off.
func (s *Service) WebhookURL() (string, error) {
	return s.st.Setting(settingWebhookURL)
}

// SetWebhookURL validates and stores the target. Empty turns it off. Only
// http/https: the panel POSTs to this address, and other schemes have no
// business being dialled by a settings field.
func (s *Service) SetWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return invalid("webhook 地址必须是 http:// 或 https:// 开头的完整地址")
		}
		if len(raw) > 2048 {
			return invalid("webhook 地址太长")
		}
	}
	return s.st.SetSetting(settingWebhookURL, raw)
}

// notifyState is the suppression ledger, kept in memory: after a restart one
// repeated notification is harmless, and persisting it would add a write to
// every event for no real gain.
type notifyState struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (s *Service) notifyLedger() *notifyState {
	s.notifyOnce.Do(func() {
		s.notifySt = &notifyState{last: map[string]time.Time{}}
	})
	return s.notifySt
}

// Notify sends one event to the webhook if configured, suppressing repeats
// of the same event+key inside notifySuppress. Delivery is best-effort and
// asynchronous: a dead webhook must never stall a login or a node handshake.
// key distinguishes subjects (a node name, an exit name); pass "" when the
// event alone is the subject.
func (s *Service) Notify(event, key, message string) {
	ledger := s.notifyLedger()
	now := time.Now()
	ledger.mu.Lock()
	k := event + "\x00" + key
	if last, ok := ledger.last[k]; ok && now.Sub(last) < notifySuppress {
		ledger.mu.Unlock()
		return
	}
	ledger.last[k] = now
	// Keep the ledger bounded; entries older than the window are useless.
	if len(ledger.last) > 512 {
		for kk, t := range ledger.last {
			if now.Sub(t) >= notifySuppress {
				delete(ledger.last, kk)
			}
		}
	}
	ledger.mu.Unlock()

	go func() {
		if err := s.sendWebhook(event, message); err != nil && s.log != nil {
			s.log.Warn("webhook notify", "event", event, "error", err)
		}
	}()
}

// TestWebhook sends one test event synchronously and reports the outcome, so
// the settings page can say whether the address actually works. It bypasses
// suppression on purpose — the operator pressed the button.
func (s *Service) TestWebhook() error {
	target, err := s.WebhookURL()
	if err != nil {
		return err
	}
	if target == "" {
		return invalid("还没有填写 webhook 地址，先保存再测试")
	}
	return s.postWebhook(target, "test", "veyra 面板 webhook 测试：收到这条说明通知通道通了。")
}

func (s *Service) sendWebhook(event, message string) error {
	target, err := s.WebhookURL()
	if err != nil {
		return err
	}
	if target == "" {
		return nil // off
	}
	return s.postWebhook(target, event, message)
}

func (s *Service) postWebhook(target, event, message string) error {
	body, err := json.Marshal(map[string]string{
		"event":   event,
		"message": message,
		"time":    time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "veyra-panel-webhook")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook answered %s", resp.Status)
	}
	return nil
}
