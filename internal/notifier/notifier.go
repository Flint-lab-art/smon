package notifier

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"smon/internal/config"
)

type Level string

const (
	LevelActive        Level = "active"
	LevelTimeSensitive Level = "timeSensitive"
	LevelPassive       Level = "passive"
	LevelCritical      Level = "critical"
)

type Notifier struct {
	baseURL    string
	deviceKey  string
	group      string
	quietStart time.Duration
	quietEnd   time.Duration
	quietOn    bool
	httpClient *http.Client
	dedup      map[string]time.Time
	dedupTTL   time.Duration
	mu         sync.Mutex
}

// New 构造 Notifier，解析静默时段，设 httpClient 超时 5s。
// TODO(codex): 实现。
func New(cfg config.BarkConfig) *Notifier {
	start, end, quiet := config.QuietHoursRange(cfg.QuietHours)
	return &Notifier{baseURL: strings.TrimRight(cfg.BaseURL, "/"), deviceKey: config.ResolveSecret(cfg.DeviceKey), group: cfg.Group, quietStart: start, quietEnd: end, quietOn: quiet, httpClient: &http.Client{Timeout: 5 * time.Second}, dedup: make(map[string]time.Time), dedupTTL: 5 * time.Minute}
}

// Send 发送 Bark 推送。静默时段内 active/passive 跳过，critical 始终发。
// 发送失败重试 2 次（退避 2s/4s），最终失败只打日志不返回错误（除非调用方需要）。
// TODO(codex): 实现。dedup 检查 key = title+subtitle，TTL 内不重发。
func (n *Notifier) Send(ctx context.Context, level Level, title, subtitle, body string) error {
	return n.send(ctx, title+"\x00"+subtitle, level, title, subtitle, body)
}

// SendDedup 带去重 key 的发送，key 由调用方指定（如 "backup-failed:"+jobName）。
// TODO(codex): 实现。dedup 查表 → 未过期直接返回 nil → 过期/不存在则 Send 并更新。
func (n *Notifier) SendDedup(ctx context.Context, key string, level Level, title, subtitle, body string) error {
	if n == nil {
		return fmt.Errorf("notifier is nil")
	}
	n.mu.Lock()
	if until, ok := n.dedup[key]; ok && time.Now().Before(until) {
		n.mu.Unlock()
		return nil
	}
	n.mu.Unlock()
	err := n.send(ctx, "", level, title, subtitle, body)
	if err == nil {
		n.mu.Lock()
		n.dedup[key] = time.Now().Add(n.dedupTTL)
		n.mu.Unlock()
	}
	return err
}

// SendTest 发测试推送，给 `smon notify test` 用。
// TODO(codex): 实现。调 Send(LevelActive, "smon 测试", hostname, "通知链路正常")。
func (n *Notifier) SendTest(ctx context.Context) error {
	host, _ := os.Hostname()
	return n.Send(ctx, LevelActive, "smon 测试", host, "通知链路正常")
}

func (n *Notifier) send(ctx context.Context, dedupKey string, level Level, title, subtitle, body string) error {
	if n == nil {
		return fmt.Errorf("notifier is nil")
	}
	if dedupKey != "" {
		n.mu.Lock()
		if until, ok := n.dedup[dedupKey]; ok && time.Now().Before(until) {
			n.mu.Unlock()
			return nil
		}
		n.mu.Unlock()
	}
	if n.quietOn && (level == LevelActive || level == LevelPassive) && inQuietHours(time.Now(), n.quietStart, n.quietEnd) {
		return nil
	}
	if n.baseURL == "" || n.deviceKey == "" {
		return fmt.Errorf("bark base_url and device_key are required")
	}
	u := n.baseURL + "/" + url.PathEscape(n.deviceKey) + "/" + url.PathEscape(title)
	q := url.Values{}
	if subtitle != "" {
		q.Set("subtitle", subtitle)
	}
	if body != "" {
		q.Set("body", body)
	}
	if n.group != "" {
		q.Set("group", n.group)
	}
	u += "?" + q.Encode()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if reqErr != nil {
			return reqErr
		}
		resp, reqErr := n.httpClient.Do(req)
		if reqErr == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				if dedupKey != "" {
					n.mu.Lock()
					n.dedup[dedupKey] = time.Now().Add(n.dedupTTL)
					n.mu.Unlock()
				}
				return nil
			}
			reqErr = fmt.Errorf("bark returned HTTP %d", resp.StatusCode)
		}
		err = reqErr
		if attempt < 2 {
			timer := time.NewTimer(time.Duration(attempt+1) * 2 * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	log.Printf("bark notification failed: %v", err)
	return err
}

func inQuietHours(now time.Time, start, end time.Duration) bool {
	minute := time.Duration(now.Hour())*time.Hour + time.Duration(now.Minute())*time.Minute
	if start < end {
		return minute >= start && minute < end
	}
	return minute >= start || minute < end
}
