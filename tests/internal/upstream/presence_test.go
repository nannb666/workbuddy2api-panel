package upstream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// TestSessionPresenceRequests 5.13.2 新增登录会话端点：report 必须带设备 ID 头，
// heartbeat 返回 next_heartbeat_seconds 默认 3600。
func TestSessionPresenceRequests(t *testing.T) {
	var sawReport, sawHeartbeat bool
	c := testClient(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/sessions/report"):
			sawReport = true
			if r.Method != http.MethodPost {
				t.Errorf("report method=%s want POST", r.Method)
			}
			if r.Header.Get("X-Device-Id") == "" || r.Header.Get("X-Channel-Device-Id") == "" {
				t.Errorf("report 缺 X-Device-Id 头")
			}
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Errorf("report 缺 Authorization: %q", r.Header.Get("Authorization"))
			}
			return jsonResp(200, `{"code":0,"msg":"OK","data":{}}`), nil
		case strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/sessions/heartbeat"):
			sawHeartbeat = true
			return jsonResp(200, `{"code":0,"msg":"OK","data":{"next_heartbeat_seconds":1800}}`), nil
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return jsonResp(404, `{}`), nil
		}
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1", Domain: "www.codebuddy.cn"}
	if err := c.ReportSessionPresence(a); err != nil {
		t.Fatalf("report: %v", err)
	}
	sec, err := c.SessionHeartbeat(a)
	if err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	if sec != 1800 {
		t.Errorf("next_heartbeat_seconds=%d want 1800", sec)
	}
	if !sawReport || !sawHeartbeat {
		t.Errorf("sawReport=%v sawHeartbeat=%v", sawReport, sawHeartbeat)
	}
}
