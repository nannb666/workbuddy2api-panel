package upstream

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// TestChatHeadersAlwaysSendConversationTrio 回归 issue #190：国际端点收紧通道
// 校验后，缺 X-Conversation-ID 的聊天请求会 400 / 11128（conversation id
// missing）。即使调用方没给会话 ID（零值 ChatMeta），三元组也必须齐全，
// 且兜底 ID 是 32 位 hex。
func TestChatHeadersAlwaysSendConversationTrio(t *testing.T) {
	c := &Client{}
	req, err := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	if err != nil {
		t.Fatal(err)
	}
	c.ChatHeaders(req, testAuth(), "", ChatMeta{})

	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	for _, h := range []string{
		"X-Conversation-ID",
		"X-Conversation-Request-ID",
		"X-Conversation-Message-ID",
	} {
		v := req.Header.Get(h)
		if v == "" {
			t.Fatalf("%s missing (通道校验会拒绝缺少会话三元组的请求)", h)
		}
		if !hex32.MatchString(v) {
			t.Errorf("%s = %q, want 32 hex", h, v)
		}
	}

	// 兜底会话 ID 每次请求新生成（不是常量），且与 request/message ID 不冲突。
	req2, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	c.ChatHeaders(req2, testAuth(), "", ChatMeta{})
	if req.Header.Get("X-Conversation-ID") == req2.Header.Get("X-Conversation-ID") {
		t.Error("fallback X-Conversation-ID should be fresh per request")
	}
}

// TestChatHeadersPreservesConversationID 入站带来的会话 ID 优先透传，不被兜底覆盖。
func TestChatHeadersPreservesConversationID(t *testing.T) {
	c := &Client{}
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	const conv = "0123456789abcdef0123456789abcdef"
	c.ChatHeaders(req, testAuth(), "", ChatMeta{ConversationID: conv})
	if got := req.Header.Get("X-Conversation-ID"); got != conv {
		t.Errorf("X-Conversation-ID = %q, want supplied %q", got, conv)
	}
}

// testAuth 返回最小的 CN 账号（ChatHeaders 会读 UID/凭证，nil 会解引用）。
func testAuth() *auth.Auth {
	return &auth.Auth{UID: "u1", AccessToken: "at"}
}

// TestChatHeaders513Fingerprint 对齐 5.13.2 桌面端 chat 头组的本次新增/移除项。
func TestChatHeaders513Fingerprint(t *testing.T) {
	c := &Client{}
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	const conv = "0123456789abcdef0123456789abcdef"
	const convReq = "abcdef0123456789abcdef0123456789"
	a := &auth.Auth{UID: "u1", AccessToken: "at", EnterpriseID: "e1"}
	c.ChatHeaders(req, a, "", ChatMeta{ConversationID: conv, ConversationRequestID: convReq})

	for _, h := range []string{
		"Origin", "Referer", "Accept-Language", "X-Requested-With",
		"X-Machine-ID", "X-Session-ID", "X-Stainless-Timeout",
	} {
		if got := req.Header.Get(h); got != "" {
			t.Errorf("%s 不应再出现在 chat 出站头中，实际=%q", h, got)
		}
	}
	for h, want := range map[string]string{
		"X-Product":        "SaaS",
		"X-Auth-Method":    "bearer",
		"X-Agent-Core":     "agent-cli",
		"X-Feature-Module": "local-task",
		"X-Private-Data":   "true",
	} {
		if got := req.Header.Get(h); got != want {
			t.Errorf("%s=%q want %q", h, got, want)
		}
	}
	raw, err := base64.StdEncoding.DecodeString(req.Header.Get("X-Userinfo"))
	if err != nil {
		t.Fatalf("X-Userinfo 不是合法 base64: %v", err)
	}
	var userinfo map[string]any
	if err := json.Unmarshal(raw, &userinfo); err != nil {
		t.Fatalf("X-Userinfo 不是合法 JSON: %v", err)
	}
	if userinfo["uin"] != "u1" || userinfo["owner_uin"] != "e1" || userinfo["token_source"] != "bearer" {
		t.Errorf("X-Userinfo=%v", userinfo)
	}

	if got := req.Header.Get("X-B3-ParentSpanId"); !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(got) {
		t.Errorf("X-B3-ParentSpanId=%q want 16 hex", got)
	}
	if got := req.Header.Get("X-B3-TraceId"); got != req.Header.Get("X-Trace-ID") {
		t.Errorf("X-B3-TraceId=%q want X-Trace-ID=%q", got, req.Header.Get("X-Trace-ID"))
	}
	b3 := req.Header.Get("b3")
	if !regexp.MustCompile(`^[0-9a-f]{32}-[0-9a-f]{16}-1-[0-9a-f]{16}$`).MatchString(b3) {
		t.Errorf("b3=%q 形态不符", b3)
	}
	tp := req.Header.Get("Traceparent")
	if !regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-01$`).MatchString(tp) {
		t.Errorf("traceparent=%q 形态不符", tp)
	}
	baggage := req.Header.Get("baggage")
	for _, part := range []string{
		"buddyId=", "buddyName=", "workbuddy.prompt_request_id=", "workbuddy.client_send_time=",
		"codebuddy.session_id=" + conv, "workbuddy.client_platform=pc",
		"codebuddy.conversation_request_id=" + convReq, "x-agent-intent=craft",
	} {
		if !strings.Contains(baggage, part) {
			t.Errorf("baggage=%q 缺少 %q", baggage, part)
		}
	}

	// 同一会话的 ParentSpanId 应稳定，SpanId 每次新值。
	req2, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	c.ChatHeaders(req2, a, "", ChatMeta{ConversationID: conv, ConversationRequestID: convReq})
	if req2.Header.Get("X-B3-ParentSpanId") != req.Header.Get("X-B3-ParentSpanId") {
		t.Error("同会话 X-B3-ParentSpanId 应稳定")
	}
	if req2.Header.Get("X-B3-SpanId") == req.Header.Get("X-B3-SpanId") {
		t.Error("X-B3-SpanId 每次调用应新生成")
	}
}

// TestChatHeadersPrivateDataPersonal 个人号 X-Private-Data 为 false，X-Userinfo 不含 owner_uin。
func TestChatHeadersPrivateDataPersonal(t *testing.T) {
	c := &Client{}
	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	c.ChatHeaders(req, testAuth(), "", ChatMeta{})
	if got := req.Header.Get("X-Private-Data"); got != "false" {
		t.Errorf("个人号 X-Private-Data=%q want false", got)
	}
	raw, _ := base64.StdEncoding.DecodeString(req.Header.Get("X-Userinfo"))
	var userinfo map[string]any
	if err := json.Unmarshal(raw, &userinfo); err != nil {
		t.Fatalf("X-Userinfo 解析失败: %v", err)
	}
	if _, ok := userinfo["owner_uin"]; ok {
		t.Errorf("个人号 X-Userinfo 不应含 owner_uin: %v", userinfo)
	}
}
