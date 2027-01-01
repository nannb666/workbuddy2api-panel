package session

import (
	"testing"
	"time"
)

func testTurns(contents ...string) []CanonicalTurn {
	msgs := make([]any, 0, len(contents))
	roles := []string{"system", "user", "assistant", "user", "assistant"}
	for i, c := range contents {
		role := "user"
		if i < len(roles) {
			role = roles[i]
		}
		msgs = append(msgs, map[string]any{"role": role, "content": c})
	}
	return CanonicalTurnsFromMessages(msgs)
}

func TestMerklePrefixMatcherBindMatchFork(t *testing.T) {
	m := NewMerklePrefixMatcher(time.Hour)
	ns := LCPNamespace("workbuddy", "deepseek-v4.1-flash", "scope-1")
	if ns == "" {
		t.Fatal("namespace empty")
	}
	base := testTurns("system prompt", "first user", "assistant answer")
	fps, min := m.Prepare(base)
	if len(fps) < 3 || min != 2 {
		t.Fatalf("prepare fps=%d min=%d want >=3/2", len(fps), min)
	}
	sid := m.BindFingerprints(ns, fps, min, "acct-1")
	if sid == "" {
		t.Fatal("bind returned empty session id")
	}
	match, ok := m.MatchFingerprints(ns, fps, min)
	if !ok || match.AuthID != "acct-1" || match.SessionID != sid {
		t.Fatalf("match=%+v ok=%v want auth acct-1 session %s", match, ok, sid)
	}

	// 继续追加一轮：最长前缀仍应命中同一会话。
	extended := testTurns("system prompt", "first user", "assistant answer", "second user")
	extFPS, extMin := m.Prepare(extended)
	match, ok = m.MatchFingerprints(ns, extFPS, extMin)
	if !ok || match.AuthID != "acct-1" || match.SessionID != sid || match.IsFork {
		t.Fatalf("extended match=%+v ok=%v want continuation", match, ok)
	}

	// 同一 system+user 后分叉：应识别为 fork，不能覆盖原会话绑定。
	fork := testTurns("system prompt", "first user", "different assistant")
	forkFPS, forkMin := m.Prepare(fork)
	match, ok = m.MatchFingerprints(ns, forkFPS, forkMin)
	if !ok || match.AuthID != "acct-1" || !match.IsFork || match.SessionID == sid {
		t.Fatalf("fork match=%+v ok=%v want fork with new session", match, ok)
	}
}

func TestMerklePrefixMatcherTouchDoesNotOverwrite(t *testing.T) {
	m := NewMerklePrefixMatcher(time.Hour)
	ns := LCPNamespace("workbuddy", "m", "scope")
	fps, min := m.Prepare(testTurns("sys", "user"))
	sid := m.BindFingerprints(ns, fps, min, "a")
	if sid == "" {
		t.Fatal("bind failed")
	}
	if m.TouchFingerprints(ns, fps, min, "a") != true {
		t.Fatal("touch same auth should succeed")
	}
	if m.TouchFingerprints(ns, fps, min, "b") != false {
		t.Fatal("delayed success for another auth must not overwrite binding")
	}
	match, ok := m.MatchFingerprints(ns, fps, min)
	if !ok || match.AuthID != "a" {
		t.Fatalf("binding overwritten: %+v", match)
	}
	if !m.RemoveFingerprints(ns, fps, "a") {
		t.Fatal("remove expected auth failed")
	}
	if m.RemoveFingerprints(ns, fps, "a") {
		t.Fatal("second remove should be no-op")
	}
}

func TestRouterLCPStickyAcrossTurns(t *testing.T) {
	r := New(Config{
		TTL: time.Hour,
		AvailableForModel: func(string) []string {
			return []string{"a"}
		},
	})
	ns := LCPNamespace("workbuddy", "m", "scope")
	info := RequestInfo{Turns: testTurns("sys", "first user")}
	got := r.LookupRequest(info, ns, []string{"m"})
	if got.OK || got.Preserved || !got.LCP || len(got.LCPFingerprints) == 0 {
		t.Fatalf("cold lookup=%+v want LCP candidate", got)
	}
	sid := r.BindRequest(info, ns, "", "a", got, false)
	if sid == "" {
		t.Fatal("bind request returned empty session")
	}

	// 第二轮：消息追加，LCP 命中并复用同一账号。
	info2 := RequestInfo{Turns: testTurns("sys", "first user", "assistant answer", "second user")}
	got2 := r.LookupRequest(info2, ns, []string{"m"})
	if !got2.OK || got2.UID != "a" || !got2.LCP || !got2.LCPMatched {
		t.Fatalf("second lookup=%+v want LCP hit on a", got2)
	}
	// 条件删除：错误账号不删，正确账号才删。
	r.RemoveRequest(info2, ns, "b", got2)
	got3 := r.LookupRequest(info2, ns, []string{"m"})
	if !got3.OK || got3.UID != "a" {
		t.Fatalf("wrong auth removed binding: %+v", got3)
	}
	r.RemoveRequest(info2, ns, "a", got3)
	got4 := r.LookupRequest(info2, ns, []string{"m"})
	if got4.OK || !got4.LCP || got4.LCPMatched {
		t.Fatalf("removed binding should be LCP miss: %+v", got4)
	}
}

func TestRouterParentChildBinding(t *testing.T) {
	r := New(Config{TTL: time.Hour, Available: func() []string { return []string{"p"} }})
	r.Bind("parent", "p")
	child := RequestInfo{SessionID: "child", ParentSessionID: "parent", IsSubagent: true}
	got := r.LookupRequest(child, "", nil)
	if !got.OK || got.UID != "p" || !got.FallbackHit {
		t.Fatalf("child lookup=%+v want parent binding fallback", got)
	}
	r.BindRequest(child, "", got.UID, "p", got, false)
	if uid, ok := r.LookupForModel("child", ""); !ok || uid != "p" {
		t.Fatalf("child own binding=%s/%v want p", uid, ok)
	}
	// 普通父子会话成功后会同时维护父 alias；subagent 只绑自身。
	normal := RequestInfo{SessionID: "normal-child", ParentSessionID: "normal-parent"}
	r.BindRequest(normal, "", "", "p", LookupResult{}, true)
	if uid, ok := r.LookupForModel("normal-parent", ""); !ok || uid != "p" {
		t.Fatalf("normal parent alias=%s/%v want p", uid, ok)
	}
}

func TestRouterCapacityLRU(t *testing.T) {
	r := New(Config{TTL: time.Hour, MaxEntries: 2, Available: func() []string { return []string{"a", "b", "c"} }})
	r.Bind("k1", "a")
	r.Bind("k2", "b")
	r.Bind("k1", "a") // 访问 k1，使其成为最近使用
	r.Bind("k3", "c")
	if r.Count() != 2 {
		t.Fatalf("count=%d want 2", r.Count())
	}
	if _, ok := r.LookupForModel("k1", ""); !ok {
		t.Fatal("recent k1 should survive LRU eviction")
	}
	if _, ok := r.LookupForModel("k2", ""); ok {
		t.Fatal("oldest k2 should be evicted")
	}
	if _, ok := r.LookupForModel("k3", ""); !ok {
		t.Fatal("newest k3 should exist")
	}
}

func TestMerklePrefixMatcherSessionCount(t *testing.T) {
	m := NewMerklePrefixMatcher(time.Hour)
	ns := LCPNamespace("workbuddy", "m", "scope")
	fps1, min1 := m.Prepare(testTurns("sys", "user one"))
	fps2, min2 := m.Prepare(testTurns("sys", "user two"))
	m.BindFingerprints(ns, fps1, min1, "a")
	m.BindFingerprints(ns, fps2, min2, "b")
	if got := m.SessionCount(); got != 2 {
		t.Fatalf("SessionCount=%d want 2", got)
	}
	// 同一会话追加前缀不应增加逻辑会话数。
	ext, minExt := m.Prepare(testTurns("sys", "user one", "assistant", "next"))
	m.BindFingerprints(ns, ext, minExt, "a")
	if got := m.SessionCount(); got != 2 {
		t.Fatalf("SessionCount after extension=%d want 2", got)
	}
}
