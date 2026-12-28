// chat_identity.go 从小浣熊桌面客户端抓包与 raccoon2api-hub 吸收的 chat 指纹。
package upstream

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
)

func (c *Client) SetChatSendDeviceID(v bool) { c.chatSendDeviceID = v }

// applyChatIdentityHeaders 设置 chat 的 AsyncOpenAI/SDK 指纹 + Session/Turn 头。
func (c *Client) applyChatIdentityHeaders(req *http.Request, a *auth.Auth, body []byte) {
	for key, value := range c.clientIDHeaders() {
		req.Header.Set(key, value)
	}
	req.Header.Set("User-Agent", "AsyncOpenAI/Python 2.8.0")
	req.Header.Set("X-Stainless-Lang", "python")
	req.Header.Set("X-Stainless-Package-Version", "2.8.0")
	req.Header.Set("X-Stainless-OS", "Windows")
	req.Header.Set("X-Stainless-Arch", "x64")
	req.Header.Set("X-Stainless-Runtime", "CPython")
	req.Header.Set("X-Stainless-Runtime-Version", "3.12.13")
	req.Header.Set("X-Stainless-Async", "async:asyncio")
	req.Header.Set("X-Stainless-Retry-Count", "0")
	req.Header.Set("X-Stainless-Read-Timeout", "600.0")
	req.Header.Set("X-Client-OS-Version", "10.0.26100")
	req.Header.Set("X-Request-Id", NewClientDeviceID())
	req.Header.Set("X-RACCOON-Session-ID", conversationSessionID(a.UID, body))
	req.Header.Set("X-RACCOON-Turn-ID", NewClientDeviceID())
	req.Header.Set("X-RACCOON-Call-Kind", "main")
	if c.chatSendDeviceID {
		if id := strings.TrimSpace(a.ClientDeviceID); id != "" {
			req.Header.Set("X-Client-Device-ID", id)
		}
	}
}

func conversationSessionID(uid string, body []byte) string {
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	content := ""
	for _, m := range req.Messages {
		if strings.EqualFold(m.Role, "user") {
			content = string(m.Content)
			break
		}
	}
	if content == "" {
		content = "default"
	}
	sum := sha256.Sum256([]byte(uid + "|" + content))
	h := hex.EncodeToString(sum[:])
	return "sess-0-" + h[:8]
}
