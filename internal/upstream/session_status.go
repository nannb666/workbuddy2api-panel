// session_status.go 会话吊销只读探测：GET /v2/plugin/auth/sessions/status。
//
// 该接口不刷新令牌、不修改凭证，只在 12153 / 401 之后查询服务端是否已把当前
// 会话吊销，并解析 reason/title/content/revokedAt 供面板展示“会话生命周期”。
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// SessionStatusResult 是一次 sessions/status 只读探测的脱敏结果（不含令牌）。
type SessionStatusResult struct {
	Revoked    bool      `json:"revoked"`
	Reason     string    `json:"reason,omitempty"`
	Title      string    `json:"title,omitempty"`
	Content    string    `json:"content,omitempty"`
	RevokedAt  time.Time `json:"revoked_at,omitempty"`
	HTTPStatus int       `json:"http_status,omitempty"`
}

// CheckSessionStatus 调用 GET /v2/plugin/auth/sessions/status。
func (c *Client) CheckSessionStatus(ctx context.Context, a *auth.Auth) (SessionStatusResult, error) {
	if a == nil || strings.TrimSpace(a.AccessTokenValue()) == "" {
		return SessionStatusResult{}, fmt.Errorf("no access token")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.webBase(a)+"/v2/plugin/auth/sessions/status", nil)
	if err != nil {
		return SessionStatusResult{}, err
	}
	c.CommonHeaders(req, a)
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	resp, route, err := c.doRoute(req, a, false)
	if err != nil {
		return SessionStatusResult{}, err
	}
	defer resp.Body.Close()
	raw, err := readDecodedBody(resp, 1<<20)
	if err != nil {
		return SessionStatusResult{HTTPStatus: resp.StatusCode}, fmt.Errorf("read body: %w", err)
	}
	out, recognized := parseSessionStatusPayload(raw)
	out.HTTPStatus = resp.StatusCode
	if recognized && out.Revoked {
		return out, nil
	}
	if resp.StatusCode >= 300 {
		return out, &Error{Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode,
			Msg: truncate(string(raw), 200), Route: route, HasRoute: c.ProxyPool != nil && a != nil}
	}
	return out, nil
}

func parseSessionStatusPayload(raw []byte) (SessionStatusResult, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return SessionStatusResult{}, false
	}
	var outer struct {
		Data json.RawMessage `json:"data"`
	}
	payload := trimmed
	if json.Unmarshal(trimmed, &outer) == nil && len(bytes.TrimSpace(outer.Data)) > 0 && bytes.TrimSpace(outer.Data)[0] == '{' {
		payload = outer.Data
	}
	var obj struct {
		Revoked        *bool           `json:"revoked"`
		Status         string          `json:"status"`
		Reason         string          `json:"reason"`
		Title          string          `json:"title"`
		Content        string          `json:"content"`
		Message        string          `json:"message"`
		RevokedAt      json.RawMessage `json:"revokedAt"`
		RevokedAtSnake json.RawMessage `json:"revoked_at"`
	}
	if err := json.Unmarshal(payload, &obj); err != nil {
		return SessionStatusResult{}, false
	}
	reason := strings.TrimSpace(obj.Reason)
	statusText := strings.TrimSpace(obj.Status)
	revoked := obj.Revoked != nil && *obj.Revoked
	if strings.EqualFold(reason, "session_revoked") || strings.EqualFold(statusText, "revoked") || strings.EqualFold(statusText, "session_revoked") {
		revoked = true
		if reason == "" {
			reason = "session_revoked"
		}
	}
	content := strings.TrimSpace(obj.Content)
	if content == "" {
		content = strings.TrimSpace(obj.Message)
	}
	recognized := revoked || obj.Revoked != nil || reason != "" || statusText != "" || strings.TrimSpace(obj.Title) != "" || content != ""
	if !recognized {
		return SessionStatusResult{}, false
	}
	revokedAt := parseSessionTime(obj.RevokedAt)
	if revokedAt.IsZero() {
		revokedAt = parseSessionTime(obj.RevokedAtSnake)
	}
	return SessionStatusResult{
		Revoked:   revoked,
		Reason:    reason,
		Title:     strings.TrimSpace(obj.Title),
		Content:   content,
		RevokedAt: revokedAt,
	}, true
}

func parseSessionTime(raw json.RawMessage) time.Time {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, []byte("null")) {
		return time.Time{}
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		s = strings.TrimSpace(s)
		if s == "" {
			return time.Time{}
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC()
			}
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			return unixTimeUTC(n)
		}
		return time.Time{}
	}
	var f float64
	if json.Unmarshal(b, &f) == nil && f > 0 {
		return unixTimeUTC(int64(f))
	}
	return time.Time{}
}

func unixTimeUTC(n int64) time.Time {
	if n > 1e11 {
		return time.UnixMilli(n).UTC()
	}
	return time.Unix(n, 0).UTC()
}
