// device.go 小浣熊可信设备绑定（从 xhx2api 的实测实现移植，适配本仓旧 xhx client 签名）。
package upstream

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
)

const DeviceBindPath = "/devices_current_bind"

const (
	deviceBindPlatform  = "desktop-windows"
	deviceBindOS        = "windows"
	deviceBindOSVersion = "10.0.19045"
	deviceBindApp       = "desktop"
)

// BindDevice 给账号绑定可信设备，返回上游 device_id。已绑返回 0/空并标记 bound。
func (c *Client) BindDevice(ctx context.Context, a *auth.Auth) (string, error) {
	if a == nil {
		return "", &Error{Kind: ErrClient, Status: 400, Msg: "账号为空"}
	}
	deviceID := strings.TrimSpace(a.ClientDeviceID)
	if deviceID == "" {
		deviceID = NewClientDeviceID()
	}
	body := map[string]string{
		"client_device_id_source": "unknown",
		"client_device_id":        deviceID,
		"client_platform":         deviceBindPlatform,
		"client_version":          c.currentVersion(),
		"device_name":             deviceNameOf(a.UID),
		"os":                      deviceBindOS,
		"os_version":              deviceBindOSVersion,
		"application":             deviceBindApp,
		"push_permission":         "unknown",
	}
	headers := c.authHeader(a)
	delete(headers, "x-client-platform")
	delete(headers, "x-client-version")
	headers["X-Client-Platform"] = deviceBindPlatform
	headers["X-Client-Device-ID"] = deviceID
	headers["X-Client-Version"] = c.currentVersion()
	headers["X-Request-Id"] = NewClientDeviceID()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.authBase()+DeviceBindPath, nil)
	if err != nil {
		return "", err
	}
	_ = req // actual request built by doJSON below (keeps context-free helper for now)
	resp, err := c.doJSON(http.MethodPost, c.authBase()+DeviceBindPath, body, headers)
	if err != nil {
		return "", err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		if alreadyBound(string(resp.Body)) {
			a.DeviceBound = "bound"
			a.DeviceCheckedAt = time.Now().Format(time.RFC3339)
			if a.DeviceBoundAt == "" {
				a.DeviceBoundAt = a.DeviceCheckedAt
			}
			return "", nil
		}
		return "", &Error{Kind: Classify(resp.Status, string(resp.Body)), Status: resp.Status,
			Msg: fmt.Sprintf("绑定可信设备失败（HTTP %d）：%s", resp.Status, errorText(resp.Body))}
	}
	var env struct {
		Code any `json:"code"`
		Data struct {
			DeviceID      string `json:"device_id"`
			TrustedDevice bool   `json:"trusted_device"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return "", &Error{Kind: ErrServer, Status: 502, Msg: "绑定设备返回无法解析"}
	}
	if strings.TrimSpace(env.Data.DeviceID) == "" {
		return "", &Error{Kind: ErrServer, Status: 502, Msg: "上游没有返回 device_id"}
	}
	a.ClientDeviceID = deviceID
	a.DeviceBound = "bound"
	a.DeviceBoundAt = time.Now().Format(time.RFC3339)
	a.DeviceCheckedAt = a.DeviceBoundAt
	return env.Data.DeviceID, nil
}

func alreadyBound(body string) bool {
	if !strings.Contains(body, "100002") {
		return false
	}
	lower := strings.ToLower(body)
	for _, sig := range []string{"already", "exist", "bound", "mismatch", "已绑定"} {
		if strings.Contains(lower, sig) || strings.Contains(body, sig) {
			return true
		}
	}
	return false
}

func NewClientDeviceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("crypto/rand 不可用: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

func deviceNameOf(uid string) string {
	sum := sha256.Sum256([]byte("device-name|" + uid))
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789"
	out := make([]byte, 7)
	for i := range out {
		out[i] = alphabet[int(sum[i])%len(alphabet)]
	}
	return "DESKTOP-" + string(out)
}
