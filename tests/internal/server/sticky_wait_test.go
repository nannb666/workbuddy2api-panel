package server

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/session"
)

// TestChatStickyWaitsForBoundAccount 粘性号并发满时先等待它空出名额，
// 空出后继续使用原粘性号，而不是立刻切到空闲的其他号。
func TestChatStickyWaitsForBoundAccount(t *testing.T) {
	st := newBindStore()
	sess := session.New(session.Config{
		TTL:       time.Minute,
		Store:     st,
		Available: func() []string { return []string{"bad", "good"} },
	})
	p := testPoolWith(
		&auth.Auth{UID: "bad", AccessToken: "at-bad", ExpiresAt: 9999999999},
		&auth.Auth{UID: "good", AccessToken: "at-good", ExpiresAt: 9999999999},
	)
	p.SetDefaultConcurrency(1)
	p.Acquire("bad")

	selected := make(chan string, 1)
	up := newFakeUpstream(t, func(authz string) (int, string, bool) {
		selected <- strings.TrimPrefix(authz, "Bearer ")
		return 200, sseOK, true
	})
	h := NewHandler(Config{
		Pool:              p,
		Upstream:          up,
		Session:           sess,
		SoftCooldown:      time.Minute,
		StickyWaitTimeout: time.Second,
		StickyMaxWaiting:  3,
		Live:              livecfg.New(livecfg.Snapshot{StickyWaitTimeout: time.Second, StickyMaxWaiting: 3}),
	})
	sess.Bind("conv:conv-wait", "bad")

	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"glm-5.2","messages":[],"metadata":{"conversation_id":"conv-wait"}}`)))
		done <- rec.Code
	}()
	time.Sleep(100 * time.Millisecond)
	p.Release("bad")
	code := <-done
	if code != 200 {
		t.Fatalf("code=%d want 200", code)
	}
	select {
	case got := <-selected:
		if got != "at-bad" {
			t.Fatalf("selected=%s want sticky bad after wait", got)
		}
	case <-time.After(time.Second):
		t.Fatal("no upstream request")
	}
}
