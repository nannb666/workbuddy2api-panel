package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/session"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// seedModelFamilyCache 临时注入 CN 动态模型目录（同包测试可直接改缓存），
// 测试结束恢复原值。
func seedModelFamilyCache(t *testing.T, ids ...string) {
	t.Helper()
	infos := make([]upstream.ModelInfo, 0, len(ids))
	for _, id := range ids {
		infos = append(infos, upstream.ModelInfo{ID: id, Name: id})
	}
	dynamicModelsCache.Lock()
	oldIDs, oldFetched, oldFail := dynamicModelsCache.ids, dynamicModelsCache.fetched, dynamicModelsCache.lastFail
	dynamicModelsCache.ids = infos
	dynamicModelsCache.fetched = time.Now()
	dynamicModelsCache.lastFail = time.Time{}
	dynamicModelsCache.Unlock()
	t.Cleanup(func() {
		dynamicModelsCache.Lock()
		dynamicModelsCache.ids, dynamicModelsCache.fetched, dynamicModelsCache.lastFail = oldIDs, oldFetched, oldFail
		dynamicModelsCache.Unlock()
	})
}

// TestModelFamilyFallbackAccountPriorityFirst 账号优先级是最高选号键：
// global 优先级 1 的账号 -flash 限流但 -sg 可用时，直接用该 global 号的 -sg，
// 不会因为 -paid 更便宜而退到低优先级 CN 优先级 0 的免费号。
func TestModelFamilyFallbackAccountPriorityFirst(t *testing.T) {
	seedModelFamilyCache(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash-paid")
	var chatModels, chatAuths []string
	const globalV3 = `{"code":0,"data":{
		"models":[{"id":"deepseek-v4.1-flash","name":"DeepSeek-V4.1-Flash"},{"id":"deepseek-v4.1-flash-sg","name":"DeepSeek-V4.1-Flash"}],
		"agents":[{"name":"cli","models":["deepseek-v4.1-flash","deepseek-v4.1-flash-sg"]}],
		"productFeaturesConfig":{"ModelRateLimitCap":{"lines":[{"freeId":"deepseek-v4.1-flash","paidId":"deepseek-v4.1-flash-sg","allowPaidSwitch":true}]}}
	}}`
	up := &upstream.Client{
		GlobalEnabled: true,
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/v3/config") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(globalV3)),
				}, nil
			}
			if strings.Contains(r.URL.Path, "/chat/completions") {
				raw, _ := io.ReadAll(r.Body)
				var body struct {
					Model string `json:"model"`
				}
				_ = json.Unmarshal(raw, &body)
				chatModels = append(chatModels, body.Model)
				chatAuths = append(chatAuths, r.Header.Get("Authorization"))
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sseOK)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"code":500,"msg":"no"}`)),
			}, nil
		})},
		ChatBaseCN:     "https://fake.example",
		ChatBaseGlobal: "https://fake-global.example",
	}
	gAuth := &auth.Auth{UID: "g1", AccessToken: "at-gl", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	// 预热 global 目录（FetchGlobalModelInfos 不选号、不碰 pool）。
	_ = up.FetchGlobalModelInfos(gAuth)

	p := testPoolWith(
		&auth.Auth{UID: "u-cn", AccessToken: "at-cn", ExpiresAt: 9999999999},
		gAuth,
	)
	p.SetCrossDomainFallback(true)
	p.SetAccountPriority("g1", 1)
	// g1 的主模型 -flash 被 6004 限额，但 -sg 没限流；u-cn 的 -flash 仍可用。
	p.CooldownSoftForModel("g1", time.Now().Add(time.Hour), "deepseek-v4.1-flash", "6004 model rate limit")
	h := NewHandler(Config{
		Pool:          p,
		Upstream:      up,
		GlobalEnabled: true,
		Live:          livecfg.New(livecfg.Snapshot{ModelFamilyFallback: true}),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s want 200 via global -sg", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(chatModels, []string{"deepseek-v4.1-flash-sg"}) || !reflect.DeepEqual(chatAuths, []string{"Bearer at-gl"}) {
		t.Fatalf("chat models=%v auth=%v want global priority1 直接走 -sg", chatModels, chatAuths)
	}
}

func TestModelFamilyKey(t *testing.T) {
	cases := map[string]string{
		"hy4.1-flash":              "hy4.1-flash",
		"hy4.1-flash-paid":         "hy4.1-flash",
		"deepseek-v4.1-flash-sg":   "deepseek-v4.1-flash",
		"deepseek-v4.1-flash-paid": "deepseek-v4.1-flash",
		"glm-5.3-flash-paid":       "glm-5.3-flash",
		"hy4flash-free":            "hy4flash",
		"minimax-m4-highspeed":     "minimax-m4",
		"gpt-6.1-sol":              "gpt-6.1-sol",
		"deepseek-v4-pro":          "deepseek-v4-pro",
	}
	for in, want := range cases {
		if got := modelFamilyKey(in); got != want {
			t.Errorf("modelFamilyKey(%q)=%q want %q", in, got, want)
		}
	}
}

func TestModelFamilyFallbackChain(t *testing.T) {
	seedModelFamilyCache(t, "hy4.1-flash", "hy4.1-flash-paid", "glm-5.3-flash")
	h := NewHandler(Config{
		Upstream: &upstream.Client{},
		Live:     livecfg.New(livecfg.Snapshot{ModelFamilyFallback: true}),
	})
	got := h.modelFamilyFallbackChain("cn", "hy4.1-flash", false)
	if len(got) != 2 || got[0].model != "hy4.1-flash" || got[1].model != "hy4.1-flash-paid" {
		t.Fatalf("chain=%+v want hy4.1-flash -> hy4.1-flash-paid", got)
	}
	if len(got[1].realms) != 1 || got[1].realms[0] != "cn" {
		t.Fatalf("hy4.1-flash-paid realms=%v want [cn]", got[1].realms)
	}
	// 裸名跨域打开也不改变候选实际存在的域：CN-only 的 -paid 必须锁 cn，
	// 不能把 global 账号带去撞 11102。
	hc := NewHandler(Config{
		Upstream:      &upstream.Client{},
		GlobalEnabled: true,
		Live:          livecfg.New(livecfg.Snapshot{ModelFamilyFallback: true}),
	})
	cross := hc.modelFamilyFallbackChain("cn", "hy4.1-flash", true)
	if len(cross) != 2 || len(cross[1].realms) != 1 || cross[1].realms[0] != "cn" {
		t.Fatalf("跨域候选链=%+v want -paid 仅 realms=[cn]", cross)
	}
	// 不同系列不串；未开启时空链。
	if got := h.modelFamilyFallbackChain("cn", "glm-5.3-flash", false); got != nil {
		t.Fatalf("glm-5.3-flash 没有同族候选，got %+v", got)
	}
	off := NewHandler(Config{Upstream: &upstream.Client{}})
	if got := off.modelFamilyFallbackChain("cn", "hy4.1-flash", false); got != nil {
		t.Fatalf("开关关闭应返回 nil，got %+v", got)
	}
}

// TestModelFamilyFallbackSameRequestAfter6004 同一请求里主模型 6004 后自动顺延
// 到同系列付费模型，且只成功一次；账号优先级/选号仍走原路径。
func TestModelFamilyFallbackSameRequestAfter6004(t *testing.T) {
	seedModelFamilyCache(t, "hy4.1-flash", "hy4.1-flash-paid")
	var gotModels []string
	up := &upstream.Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(raw, &body)
			gotModels = append(gotModels, body.Model)
			if body.Model == "hy4.1-flash" {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header: http.Header{
						"Content-Type": {"application/json"},
						"Retry-After":  {"3600"},
					},
					Body: io.NopCloser(strings.NewReader(`{"code":6004,"msg":"model rate limit"}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseOK)),
			}, nil
		})},
		ChatBaseCN: "https://fake.example",
	}
	p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999})
	h := NewHandler(Config{
		Pool:     p,
		Upstream: up,
		Live:     livecfg.New(livecfg.Snapshot{ModelFamilyFallback: true}),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"hy4.1-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s want 200 after family fallback", rec.Code, rec.Body)
	}
	wantModels := []string{"hy4.1-flash", "hy4.1-flash-paid"}
	if !reflect.DeepEqual(gotModels, wantModels) {
		t.Fatalf("upstream models=%v want %v", gotModels, wantModels)
	}
}

// TestModelFamilyFallbackCrossRealmLocksCandidateRealm 跨域开启时，如果回退候选
// 只在 CN 目录（deepseek-v4.1-flash-paid），回退后必须锁 cn 选号，不能把 global
// 账号也拿去撞 11102；账号优先级仍由原选号路径保留。
func TestModelFamilyFallbackCrossRealmLocksCandidateRealm(t *testing.T) {
	seedModelFamilyCache(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash-paid")
	var paidAuths []string
	up := &upstream.Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(raw, &body)
			if body.Model == "deepseek-v4.1-flash" {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Content-Type": {"application/json"}, "Retry-After": {"3600"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":6004,"msg":"model rate limit"}`)),
				}, nil
			}
			if body.Model == "deepseek-v4.1-flash-paid" {
				paidAuths = append(paidAuths, r.Header.Get("Authorization"))
				if r.Header.Get("Authorization") != "Bearer at-cn" {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"code":11102,"msg":"model not found"}`)),
					}, nil
				}
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sseOK)),
			}, nil
		})},
		ChatBaseCN: "https://fake.example",
	}
	p := testPoolWith(
		&auth.Auth{UID: "u-cn", AccessToken: "at-cn", ExpiresAt: 9999999999},
		&auth.Auth{UID: "g1", AccessToken: "at-gl", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999},
	)
	p.SetCrossDomainFallback(true)
	p.SetAccountPriority("g1", 1) // 跨域时高优先级 global 号先被选中
	h := NewHandler(Config{
		Pool:          p,
		Upstream:      up,
		GlobalEnabled: true,
		Live:          livecfg.New(livecfg.Snapshot{ModelFamilyFallback: true}),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"stream":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s want 200 after family fallback", rec.Code, rec.Body)
	}
	if !reflect.DeepEqual(paidAuths, []string{"Bearer at-cn"}) {
		t.Fatalf("paid 候选账号=%v want 只用 CN 账号 at-cn（global 不参与 CN-only 候选）", paidAuths)
	}
}

// TestModelFamilyFallbackKeepsStickyBinding 复现并防回归：主模型被 6004 限流、
// 同族 -sg 可用时，粘性绑定账号必须按候选族校验，不能因为原主模型不可用被误删。
func TestModelFamilyFallbackKeepsStickyBinding(t *testing.T) {
	seedModelFamilyCache(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash-paid")
	var chatAuths []string
	const globalV3 = `{"code":0,"data":{
		"models":[{"id":"deepseek-v4.1-flash","name":"DeepSeek-V4.1-Flash"},{"id":"deepseek-v4.1-flash-sg","name":"DeepSeek-V4.1-Flash"}],
		"agents":[{"name":"cli","models":["deepseek-v4.1-flash","deepseek-v4.1-flash-sg"]}],
		"productFeaturesConfig":{"ModelRateLimitCap":{"lines":[{"freeId":"deepseek-v4.1-flash","paidId":"deepseek-v4.1-flash-sg","allowPaidSwitch":true}]}}
	}}`
	up := &upstream.Client{
		GlobalEnabled: true,
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/v3/config") {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(globalV3))}, nil
			}
			if strings.Contains(r.URL.Path, "/chat/completions") {
				chatAuths = append(chatAuths, r.Header.Get("Authorization"))
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sseOK))}, nil
			}
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":500,"msg":"no"}`))}, nil
		})},
		ChatBaseCN:     "https://fake.example",
		ChatBaseGlobal: "https://fake-global.example",
	}
	g1 := &auth.Auth{UID: "g1", AccessToken: "at-g1", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	g2 := &auth.Auth{UID: "g2", AccessToken: "at-g2", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	_ = up.FetchGlobalModelInfos(g1)
	p := testPoolWith(g1, g2)
	p.SetScheduling(pool.RegionStrategies{Domestic: pool.RoundRobin, International: pool.RoundRobin}, pool.RegionAccountOrder{})
	p.SetCrossDomainFallback(true)
	p.SetAccountPriority("g1", 1)
	p.SetAccountPriority("g2", 1)
	for _, uid := range []string{"g1", "g2"} {
		p.CooldownSoftForModel(uid, time.Now().Add(time.Hour), "deepseek-v4.1-flash", "6004 model rate limit")
	}
	sess := session.New(session.Config{
		TTL: time.Hour,
		AvailableForModel: func(model string) []string {
			return p.AvailableUIDsForModelRealms(model, "cn", true)
		},
		AllocForModel: func(model string) []string {
			return p.WeightedAvailableUIDsForModelPriority(model, "cn", true)
		},
	})
	h := NewHandler(Config{
		Pool:          p,
		Upstream:      up,
		GlobalEnabled: true,
		Session:       sess,
		Live:          livecfg.New(livecfg.Snapshot{APIKey: "test-key", ModelFamilyFallback: true, StickyRebindOn: "any"}),
	})
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}],"metadata":{"conversation_id":"sticky-family"},"stream":true}`))
		req.Header.Set("Authorization", "Bearer test-key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d code=%d body=%s", i, rec.Code, rec.Body)
		}
	}
	if len(chatAuths) != 2 || chatAuths[0] == "" || chatAuths[0] != chatAuths[1] {
		t.Fatalf("same conversation switched account across family fallback: auths=%v", chatAuths)
	}
}

// TestModelFamilyFallbackStickyDSHStyle 模拟 DSH pi-ai 无显式会话键的真实请求：
// 通过 LCP 前缀匹配保持同一账号，而不是每轮重新随机。
func TestModelFamilyFallbackStickyDSHStyle(t *testing.T) {
	seedModelFamilyCache(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash-paid")
	var chatAuths []string
	const globalV3 = `{"code":0,"data":{
		"models":[{"id":"deepseek-v4.1-flash","name":"DeepSeek-V4.1-Flash"},{"id":"deepseek-v4.1-flash-sg","name":"DeepSeek-V4.1-Flash"}],
		"agents":[{"name":"cli","models":["deepseek-v4.1-flash","deepseek-v4.1-flash-sg"]}],
		"productFeaturesConfig":{"ModelRateLimitCap":{"lines":[{"freeId":"deepseek-v4.1-flash","paidId":"deepseek-v4.1-flash-sg","allowPaidSwitch":true}]}}
	}}`
	up := &upstream.Client{
		GlobalEnabled: true,
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/v3/config") {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(globalV3))}, nil
			}
			if strings.Contains(r.URL.Path, "/chat/completions") {
				chatAuths = append(chatAuths, r.Header.Get("Authorization"))
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sseOK))}, nil
			}
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":500,"msg":"no"}`))}, nil
		})},
		ChatBaseCN:     "https://fake.example",
		ChatBaseGlobal: "https://fake-global.example",
	}
	g1 := &auth.Auth{UID: "g1", AccessToken: "at-g1", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	g2 := &auth.Auth{UID: "g2", AccessToken: "at-g2", Domain: "www.workbuddy.ai", ExpiresAt: 9999999999}
	_ = up.FetchGlobalModelInfos(g1)
	p := testPoolWith(g1, g2)
	p.SetScheduling(pool.RegionStrategies{Domestic: pool.RoundRobin, International: pool.RoundRobin}, pool.RegionAccountOrder{})
	p.SetCrossDomainFallback(true)
	p.SetAccountPriority("g1", 1)
	p.SetAccountPriority("g2", 1)
	for _, uid := range []string{"g1", "g2"} {
		p.CooldownSoftForModel(uid, time.Now().Add(time.Hour), "deepseek-v4.1-flash", "6004 model rate limit")
	}
	sess := session.New(session.Config{
		TTL: time.Hour,
		AvailableForModel: func(model string) []string {
			return p.AvailableUIDsForModelRealms(model, "cn", true)
		},
		AllocForModel: func(model string) []string {
			return p.WeightedAvailableUIDsForModelPriority(model, "cn", true)
		},
	})
	h := NewHandler(Config{
		Pool:          p,
		Upstream:      up,
		GlobalEnabled: true,
		Session:       sess,
		Live:          livecfg.New(livecfg.Snapshot{APIKey: "test-key", ModelFamilyFallback: true, StickyRebindOn: "any"}),
	})
	bodies := []string{
		`{"model":"deepseek-v4.1-flash","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"hello"}],"stream":true}`,
		`{"model":"deepseek-v4.1-flash","messages":[{"role":"system","content":"You are a coding agent."},{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"next"}],"stream":true}`,
	}
	for i, body := range bodies {
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-key")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d code=%d body=%s", i, rec.Code, rec.Body)
		}
	}
	if len(chatAuths) != 2 || chatAuths[0] == "" || chatAuths[0] != chatAuths[1] {
		t.Fatalf("DSH-style LCP sticky switched account: auths=%v", chatAuths)
	}
}
