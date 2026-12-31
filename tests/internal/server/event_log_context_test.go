package server

import (
	"encoding/json"
	"fmt"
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

// archiveContext 的 O(n) 快路径：大消息数组只留最近、结果不超过 16KB。
func TestArchiveContextKeepsNewestTailUnderLimit(t *testing.T) {
	msgs := make([]any, 400)
	for i := 0; i < len(msgs); i++ {
		msgs[i] = map[string]any{
			"role":    "user",
			"content": fmt.Sprintf("msg-%03d-", i) + strings.Repeat("上下文", 200),
		}
	}
	body, err := json.Marshal(map[string]any{"messages": msgs})
	if err != nil {
		t.Fatal(err)
	}
	got := archiveContext(body)
	if len(got) == 0 || len(got) > contextMaxBytes {
		t.Fatalf("archiveContext len=%d want 1..%d", len(got), contextMaxBytes)
	}
	var out struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatalf("invalid context json: %v", err)
	}
	if len(out.Messages) == 0 {
		t.Fatal("no messages kept")
	}
	if !strings.Contains(out.Messages[len(out.Messages)-1].Content, "msg-399-") {
		t.Fatalf("newest message not kept: %q", out.Messages[len(out.Messages)-1].Content[:20])
	}
	if strings.Contains(out.Messages[0].Content, "msg-000-") {
		t.Fatal("oldest message should have been dropped")
	}
}

// 小上下文必须原样保留 messages/system。
func TestArchiveContextKeepsSmallContext(t *testing.T) {
	body := []byte(`{"system":"sys","messages":[{"role":"user","content":"hi"}],"prompt":"p"}`)
	got := archiveContext(body)
	var out struct {
		System   string `json:"system"`
		Prompt   string `json:"prompt"`
		Messages []any  `json:"messages"`
	}
	if err := json.Unmarshal(got, &out); err != nil {
		t.Fatal(err)
	}
	if out.System != "sys" || out.Prompt != "p" || len(out.Messages) != 1 {
		t.Fatalf("small context changed: %s", got)
	}
}
