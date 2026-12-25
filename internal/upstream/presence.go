// presence.go 官方 5.13.2 新增的「登录会话存在」服务：
//
//	POST /v2/plugin/auth/sessions/report    （登录后按设备上报一次）
//	POST /v2/plugin/auth/sessions/heartbeat （周期心跳，响应 next_heartbeat_seconds=3600）
//
// 5.13.2 起官方客户端（SessionPresenceService）登录后 500ms 内先 report 再 heartbeat，
// 之后按服务端下发的 next_heartbeat_seconds 周期续心跳；这两个端点是 5.13.2 相对
// 5.12.3 唯一的登录协议新增项。网关此前的账号掉登录（401）与缺失该会话保活可能相关。
package upstream

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

const (
	sessionReportPath    = "/v2/plugin/auth/sessions/report"
	sessionHeartbeatPath = "/v2/plugin/auth/sessions/heartbeat"
)

// sessionPresenceRequest 构造会话存在请求（Authorization + 桌面公共头）。
// report 必须带 X-Device-Id/X-Channel-Device-Id，否则上游 400（实测）。
func (c *Client) sessionPresenceRequest(a *auth.Auth, path string, deviceID, deviceName string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodPost, c.chatBase(a)+path, nil)
	if err != nil {
		return nil, err
	}
	c.CommonHeaders(req, a)
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	req.Header.Set("X-User-Id", a.UID)
	if d := a.DomainValue(); d != "" {
		req.Header.Set("X-Domain", d)
	}
	if deviceID != "" {
		// 官方 device-report 头（5.13.2）：同一个 device_id 在 auth/state 与 report 共用。
		req.Header.Set("X-Device-Id", deviceID)
		req.Header.Set("X-Channel-Device-Id", deviceID)
		if deviceName != "" {
			req.Header.Set("X-Device-Name", url.QueryEscape(deviceName))
		}
	}
	return req, nil
}

// ReportSessionPresence 上报当前设备的登录会话（兼容旧调用：无设备 id 时按 uid 派生）。
func (c *Client) ReportSessionPresence(a *auth.Auth) error {
	return c.ReportSessionPresenceWithDevice(a, "", "")
}

// ReportSessionPresenceWithDevice 上报登录会话，带账号自己的 device id/name。
func (c *Client) ReportSessionPresenceWithDevice(a *auth.Auth, deviceID, deviceName string) error {
	if a == nil || a.AccessTokenValue() == "" {
		return nil
	}
	if deviceID == "" {
		deviceID = deriveAccountStableID(a.UID, "device-report")
	}
	req, err := c.sessionPresenceRequest(a, sessionReportPath, deviceID, deviceName)
	if err != nil {
		return err
	}
	_, err = c.doJSON(req, a)
	return err
}

// SessionHeartbeat 发送一次登录会话心跳，返回服务端建议的下次心跳秒数（缺省 3600）。
func (c *Client) SessionHeartbeat(a *auth.Auth) (int, error) {
	if a == nil || a.AccessTokenValue() == "" {
		return 0, nil
	}
	req, err := c.sessionPresenceRequest(a, sessionHeartbeatPath, "", "")
	if err != nil {
		return 0, err
	}
	data, err := c.doJSON(req, a)
	if err != nil {
		return 0, err
	}
	var out struct {
		NextHeartbeatSeconds int `json:"next_heartbeat_seconds"`
	}
	_ = json.Unmarshal(data, &out)
	if out.NextHeartbeatSeconds <= 0 {
		return 0, nil
	}
	return out.NextHeartbeatSeconds, nil
}
