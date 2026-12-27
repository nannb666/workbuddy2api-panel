package upstream

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

func TestCheckSessionStatusParsesRevoked(t *testing.T) {
	var seen bool
	c := testClient(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/sessions/status") {
			seen = true
			return jsonResp(200, `{"data":{"revoked":true,"reason":"session_revoked","title":"已下线","content":"请重新登录","revokedAt":"2026-12-27T10:00:00Z"}}`), nil
		}
		return jsonResp(404, `{}`), nil
	})
	res, err := c.CheckSessionStatus(context.Background(), &auth.Auth{AccessToken: "at", UID: "u1", Domain: "www.workbuddy.cn"})
	if err != nil || !seen || !res.Revoked || res.Reason != "session_revoked" || res.Title != "已下线" || res.RevokedAt.IsZero() {
		t.Fatalf("res=%+v err=%v seen=%v", res, err, seen)
	}
}
