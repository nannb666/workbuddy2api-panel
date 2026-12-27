// auth_sessions.go WorkBuddy 设备会话管理接口（非 /v2 业务信封格式，顶层直接是结果）。
//
//	GET  {webBase}/v2/plugin/auth/sessions
//	POST {webBase}/v2/plugin/auth/sessions/revoke  body {"device_id":"..."}
//
// 只接受 accessToken（Authorization: Bearer）；refreshToken 会 10034 invalid access token。
package upstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// AuthSessionEntry 是 known_devices[].sessions[] 的一项。
type AuthSessionEntry struct {
	SessionID    string `json:"session_id"`
	TerminalType string `json:"terminal_type"`
	CreatedAt    int64  `json:"created_at"`
	LoginTime    int64  `json:"login_time"`
	LastActive   int64  `json:"last_active"`
	LastRefresh  int64  `json:"last_refresh"`
}

// AuthDeviceEntry 是 known_devices[] 的一项。
type AuthDeviceEntry struct {
	DeviceID              string             `json:"device_id"`
	DeviceName            string             `json:"device_name"`
	TerminalType          string             `json:"terminal_type"`
	ClientVersion         string             `json:"client_version"`
	ClientPlatform        string             `json:"client_platform"`
	ClientPlatformLabel   string             `json:"client_platform_label"`
	ClientProduct         string             `json:"client_product"`
	UserAgent             string             `json:"user_agent"`
	LastActiveRegionIP    string             `json:"last_active_region_ip"`
	LastActiveRegionLabel string             `json:"last_active_region_label"`
	LoginTime             int64              `json:"login_time"`
	LastActive            int64              `json:"last_active"`
	LastRefresh           int64              `json:"last_refresh"`
	Sessions              []AuthSessionEntry `json:"sessions"`
}

// AuthSessionsSnapshot 是 GET /v2/plugin/auth/sessions 的响应。
type AuthSessionsSnapshot struct {
	CurrentDeviceID    string            `json:"current_device_id"`
	KnownDevices       []AuthDeviceEntry `json:"known_devices"`
	UnknownDeviceCount int               `json:"unknown_device_count"`
}

// AuthRevokeResult 是 POST /v2/plugin/auth/sessions/revoke 的响应。
type AuthRevokeResult struct {
	RevokedSessionIDs     []string `json:"revoked_session_ids"`
	UnprocessedSessionIDs []string `json:"unprocessed_session_ids"`
}

func (c *Client) authSessionsHeaders(req *http.Request, a *auth.Auth) {
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	req.Header.Set("Accept", "application/json")
	if d := a.DomainValue(); d != "" {
		req.Header.Set("X-Domain", d)
	}
	if ua := c.userAgent(a); ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	c.injectDeviceToken(req, a)
}

// authSessionsJSON 发请求并返回原始 body。该接口不与 apiEnvelope 同形，不能走 doJSON。
func (c *Client) authSessionsJSON(req *http.Request, a *auth.Auth) ([]byte, error) {
	resp, route, err := c.doRoute(req, a, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := readDecodedBody(resp, 1<<20)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, &Error{Kind: Classify(resp.StatusCode, string(raw)), Status: resp.StatusCode,
			Msg: truncate(string(raw), 200), Route: route, HasRoute: c.ProxyPool != nil && a != nil}
	}
	return raw, nil
}

// ListAuthSessions 查询账号的设备/会话列表。
func (c *Client) ListAuthSessions(a *auth.Auth) (*AuthSessionsSnapshot, error) {
	if a == nil || a.AccessTokenValue() == "" {
		return nil, fmt.Errorf("no access token")
	}
	req, err := http.NewRequest(http.MethodGet, c.webBase(a)+"/v2/plugin/auth/sessions", nil)
	if err != nil {
		return nil, err
	}
	c.authSessionsHeaders(req, a)
	raw, err := c.authSessionsJSON(req, a)
	if err != nil {
		return nil, err
	}
	var out AuthSessionsSnapshot
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse auth sessions: %w", err)
	}
	return &out, nil
}

// RevokeAuthDevice 踢掉指定 device_id 的所有会话（上游 input 只接受 device_id 一个字段）。
func (c *Client) RevokeAuthDevice(a *auth.Auth, deviceID string) (*AuthRevokeResult, error) {
	if a == nil || a.AccessTokenValue() == "" {
		return nil, fmt.Errorf("no access token")
	}
	if deviceID == "" {
		return nil, fmt.Errorf("empty device_id")
	}
	body, _ := json.Marshal(map[string]string{"device_id": deviceID})
	req, err := http.NewRequest(http.MethodPost, c.webBase(a)+"/v2/plugin/auth/sessions/revoke", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.authSessionsHeaders(req, a)
	req.Header.Set("Content-Type", "application/json")
	raw, err := c.authSessionsJSON(req, a)
	if err != nil {
		return nil, err
	}
	var out AuthRevokeResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse auth revoke: %w", err)
	}
	return &out, nil
}
