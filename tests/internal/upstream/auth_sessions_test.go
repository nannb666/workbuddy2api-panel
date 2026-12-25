package upstream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

func TestAuthSessionsListAndRevoke(t *testing.T) {
	var sawRevoke bool
	c := testClient(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/sessions"):
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
				t.Errorf("missing bearer")
			}
			return jsonResp(200, `{"current_device_id":"d1","known_devices":[{"device_id":"d1","device_name":"me","sessions":[{"session_id":"s1"}]}],"unknown_device_count":0}`), nil
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/v2/plugin/auth/sessions/revoke"):
			sawRevoke = true
			return jsonResp(200, `{"revoked_session_ids":["s1"],"unprocessed_session_ids":[]}`), nil
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			return jsonResp(404, `{}`), nil
		}
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1", Domain: "www.workbuddy.cn"}
	snap, err := c.ListAuthSessions(a)
	if err != nil || snap.CurrentDeviceID != "d1" || len(snap.KnownDevices) != 1 {
		t.Fatalf("snap=%+v err=%v", snap, err)
	}
	res, err := c.RevokeAuthDevice(a, "d1")
	if err != nil || len(res.RevokedSessionIDs) != 1 || !sawRevoke {
		t.Fatalf("res=%+v err=%v saw=%v", res, err, sawRevoke)
	}
}
