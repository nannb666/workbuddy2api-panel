package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/reqlog"
)

// 请求上下文必须默认写死记录到事件里（不再有开关）。
func TestRequestEventRecordsContextByDefault(t *testing.T) {
	up := newFakeUpstream(t, func(string) (int, string, bool) { return 200, sseOK, true })
	reqLog := reqlog.New(reqlog.Config{})
	h := NewHandler(Config{
		Pool:       testPoolWith(&auth.Auth{UID: "u-ctx", AccessToken: "at1", ExpiresAt: 9999999999}),
		Upstream:   up,
		RequestLog: reqLog,
	})
	body := `{"model":"glm-5.2","stream":true,"reasoning_effort":"high","messages":[{"role":"user","content":"上下文探针"}]}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
	if rec.Code != 200 {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
	}
	s := reqLog.Snapshot()
	if len(s.Recent) != 1 {
		t.Fatalf("recent=%d", len(s.Recent))
	}
	e := s.Recent[0]
	if !strings.Contains(string(e.Context), "上下文探针") {
		t.Fatalf("context not recorded: %q", e.Context)
	}
	if e.Mode != "stream" {
		t.Fatalf("mode=%q want stream", e.Mode)
	}
	if e.ReasoningEffortRequested != "high" {
		t.Fatalf("reasoning_effort_requested=%q want high", e.ReasoningEffortRequested)
	}
}
