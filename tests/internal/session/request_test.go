package session

import (
	"net/http"
	"strings"
	"testing"
)

func TestExtractRequestDSHStyleNoExplicit(t *testing.T) {
	body := []byte(`{"model":"deepseek-v4.1-flash","stream":true,"messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"hello"}]}`)
	info := ExtractRequest(http.Header{}, body)
	if info.SessionID != "" || info.Explicit {
		t.Fatalf("DSH request should not have explicit session: %+v", info)
	}
	if !strings.HasPrefix(info.DerivedID, "d-") {
		t.Fatalf("derived id=%q want d-...", info.DerivedID)
	}
	if len(info.Turns) != 2 {
		t.Fatalf("turns=%d want 2", len(info.Turns))
	}
}

func TestExtractRequestExplicitHeadersAndParent(t *testing.T) {
	h := http.Header{}
	h.Set("X-Session-ID", "child-1")
	h.Set("X-Parent-Session-ID", "parent-1")
	info := ExtractRequest(h, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if info.SessionID != "header:child-1" || info.ParentSessionID != "header:parent-1" || !info.IsSubagent || !info.Explicit {
		t.Fatalf("header child=%+v", info)
	}

	h2 := http.Header{}
	h2.Set("X-Openai-Subagent", "guardian")
	h2.Set("X-Session-ID", "guardian-1")
	info2 := ExtractRequest(h2, []byte(`{"parent_session_id":"parent-2","messages":[{"role":"user","content":"hi"}]}`))
	if !info2.IsGuardian || info2.ParentSessionID == "" {
		t.Fatalf("guardian parent=%+v", info2)
	}

	h3 := http.Header{}
	h3.Set("x-deepseek-harness-session-id", "dsh-1")
	info3 := ExtractRequest(h3, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
	if info3.SessionID != "deepseek:dsh-1" || !info3.Explicit {
		t.Fatalf("deepseek header=%+v", info3)
	}
}

func TestExtractRequestBodyKeysAndFork(t *testing.T) {
	info := ExtractRequest(http.Header{}, []byte(`{"prompt_cache_key":"pck-1","messages":[{"role":"user","content":"hi"}]}`))
	if info.SessionID != "pck:pck-1" || !info.Explicit {
		t.Fatalf("pck=%+v", info)
	}
	info2 := ExtractRequest(http.Header{}, []byte(`{"metadata":{"conversation_id":"conv-1"},"messages":[{"role":"user","content":"hi"}]}`))
	if info2.SessionID != "conv:conv-1" || !info2.Explicit {
		t.Fatalf("conv=%+v", info2)
	}
	info3 := ExtractRequest(http.Header{}, []byte(`{"session_id":"child","forked_from_id":"parent","messages":[{"role":"user","content":"hi"}]}`))
	if info3.SessionID != "session:child" || info3.ParentSessionID != "fork:parent" || !info3.IsFork {
		t.Fatalf("fork=%+v", info3)
	}
}
