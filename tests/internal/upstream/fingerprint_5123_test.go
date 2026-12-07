package upstream

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// 5.12.3 指纹：UA / X-Client-* / X-Agent-* / X-Stainless-* 与官方一致。
func TestFingerprint5123Headers(t *testing.T) {
	cn := &auth.Auth{UID: "u1", AccessToken: "at", Domain: "www.workbuddy.cn"}
	gl := &auth.Auth{UID: "u2", AccessToken: "at", Domain: "www.workbuddy.ai"}

	c := &Client{ChatBaseCN: "https://cn.example", ChatBaseGlobal: "https://gl.example"}

	req, _ := http.NewRequest("POST", "https://cn.example/v2/chat/completions", nil)
	c.ChatHeaders(req, cn, "", ChatMeta{})
	h := req.Header
	if got := h.Get("X-Client-Version"); got != "5.12.3" {
		t.Errorf("cn X-Client-Version=%q", got)
	}
	if got := h.Get("X-Client-Platform"); got != "windows" {
		t.Errorf("cn X-Client-Platform=%q", got)
	}
	if got := h.Get("X-Client-Product"); got != "WorkBuddy" {
		t.Errorf("cn X-Client-Product=%q", got)
	}
	if got := h.Get("X-Agent-Intent"); got != "craft" {
		t.Errorf("X-Agent-Intent=%q", got)
	}
	if got := h.Get("X-Agent-Type"); got != "main" {
		t.Errorf("X-Agent-Type=%q", got)
	}
	if got := h.Get("X-Agent-Runtime"); got != "local-agent" {
		t.Errorf("X-Agent-Runtime=%q", got)
	}
	if got := h.Get("X-Stainless-Package-Version"); got != "7.39.0" {
		t.Errorf("stainless package=%q", got)
	}
	if got := h.Get("X-Stainless-Runtime-Version"); got != "v22.21.1" {
		t.Errorf("stainless runtime=%q", got)
	}
	if got := h.Get("Accept"); got != "application/json" {
		t.Errorf("chat Accept=%q want application/json", got)
	}
	if ua := h.Get("User-Agent"); ua != "WorkBuddy/5.12.3 WorkBuddy/5.12.3 CLI/2.181.0" {
		t.Errorf("cn UA=%q", ua)
	}

	req2, _ := http.NewRequest("POST", "https://gl.example/v2/chat/completions", nil)
	c.ChatHeaders(req2, gl, "", ChatMeta{})
	if got := req2.Header.Get("X-Client-Product"); got != "workbuddy-ai" {
		t.Errorf("global X-Client-Product=%q", got)
	}
	if ua := req2.Header.Get("User-Agent"); ua != "workbuddy-ai/5.12.3 workbuddy-ai/5.12.3 CLI/2.181.0" {
		t.Errorf("global UA=%q", ua)
	}
}

// 5.12.3 出站 body 字段：cache_retention / harnessMetadata / initiator。
func TestFingerprint5123BodyFields(t *testing.T) {
	body := []byte(`{"model":"glm-5.2","messages":[{"role":"system","content":"s"},{"role":"user","content":"hi"}]}`)
	out := PrepareBodyOpt(body, true)
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["cache_retention"] != "long" {
		t.Errorf("cache_retention=%v", got["cache_retention"])
	}
	ev, _ := got["extra_vars"].(map[string]any)
	if ev == nil {
		t.Fatalf("extra_vars missing: %s", out)
	}
	if ev["initiator"] != "user" {
		t.Errorf("initiator=%v", ev["initiator"])
	}
	meta, _ := ev["harnessMetadata"].(string)
	if meta == "" {
		t.Fatalf("harnessMetadata missing: %v", ev)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(meta), &m); err != nil {
		t.Fatalf("harnessMetadata not JSON: %v", err)
	}
	if m["harnessVersion"] != "2.181.0" || m["schemaVersion"] != float64(1) {
		t.Errorf("harnessMetadata=%v", m)
	}

	// 显式值不覆盖。
	body2 := []byte(`{"model":"glm-5.2","cache_retention":"short","messages":[{"role":"user","content":"hi"}]}`)
	out2 := PrepareBodyOpt(body2, true)
	var got2 map[string]any
	json.Unmarshal(out2, &got2)
	if got2["cache_retention"] != "short" {
		t.Errorf("explicit cache_retention overwritten: %v", got2["cache_retention"])
	}
}

// 桌面端上报指纹：5.12.3 / 国内 releaseDate+commit。
func TestFingerprint5123DesktopValues(t *testing.T) {
	if got := fingerprintReleaseDate(nil); got != 1796233798698 {
		t.Errorf("cn releaseDate=%d", got)
	}
	if got := fingerprintCommit(nil); got != "ecf7b820832c1ea9d8139651012fe64f67514636" {
		t.Errorf("cn commit=%q", got)
	}
	gl := &auth.Auth{Domain: "www.workbuddy.ai"}
	if got := fingerprintReleaseDate(gl); got != 1796305487967 {
		t.Errorf("global releaseDate=%d", got)
	}
	if got := fingerprintCommit(gl); got != "0c00400aa0ad242b3dee2db21d6260361b230804" {
		t.Errorf("global commit=%q", got)
	}
}
