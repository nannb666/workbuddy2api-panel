package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	xhxserver "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/server"
)

// mappingProbeHandler 用最小 xhx handler 仅构造路由候选展开所需的目录（不发包）。
func mappingRouter(live livecfg.Snapshot) *ProviderRouter {
	return &ProviderRouter{
		Main:      &Handler{},
		XHX:       (*xhxserver.Handler)(nil),
		XHXPrefix: "xhx:",
	}
}

func candidateStrings(cs []mappedCandidate) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Source+"/"+c.Model)
	}
	return out
}

func assertCandidates(t *testing.T, got []mappedCandidate, want []string) {
	t.Helper()
	actual := candidateStrings(got)
	if len(actual) != len(want) {
		t.Fatalf("candidates=%v，want %v", actual, want)
	}
	for i := range want {
		if actual[i] != want[i] {
			t.Fatalf("candidates=%v，want %v", actual, want)
		}
	}
}

// 裸 ID + strip_sn：显式来源前缀按普通名展开（不带 cn:/xhx:），
// 顺序按 preferred_sources；裸候选按来源目录支持情况自动归属。
func TestRouteCandidatesBareIDs(t *testing.T) {
	live := livecfg.Snapshot{
		BareModelIDs:     true,
		XHXStripSN:       true,
		PreferredSources: []string{"cn", "xhx", "global"},
	}
	p := mappingRouter(live)
	// 显式写来源时不需要任何前缀，顺序照 preferred_sources。
	assertCandidates(t, p.routeCandidates("deepseek-v4.1-flash|xhx:deepseek-v4-1-flash-1214", live), []string{
		"cn/deepseek-v4.1-flash",
		"xhx/deepseek-v4-1-flash-1214",
		"global/deepseek-v4.1-flash",
	})
	// 优先级改为小浣熊第一 → 小浣熊排前，三域仍按优先级依次互备负载。
	live.PreferredSources = []string{"xhx", "cn", "global"}
	assertCandidates(t, p.routeCandidates("deepseek-v4.1-flash|xhx:deepseek-v4-1-flash-1214", live), []string{
		"xhx/deepseek-v4-1-flash-1214",
		"cn/deepseek-v4.1-flash",
		"global/deepseek-v4.1-flash",
	})
}

// 裸 ID 关闭：WorkBuddy 候选必须带 cn:/global: 前缀，小浣熊候选带 xhx: 前缀。
func TestRouteCandidatesPrefixed(t *testing.T) {
	live := livecfg.Snapshot{
		BareModelIDs:     false,
		XHXStripSN:       false,
		PreferredSources: []string{"cn", "xhx", "global"},
	}
	p := mappingRouter(live)
	assertCandidates(t, p.routeCandidates("deepseek-v4.1-flash|xhx:sn-deepseek-v4-1-flash-1214", live), []string{
		"cn/cn:deepseek-v4.1-flash",
		"xhx/sn-deepseek-v4-1-flash-1214",
		"global/global:deepseek-v4.1-flash",
	})
}

// strip_sn 关闭时小浣熊候选写裸名也照原样发送（不自动补 sn-）。
func TestRouteCandidatesStripSNOff(t *testing.T) {
	live := livecfg.Snapshot{
		BareModelIDs:     true,
		XHXStripSN:       false,
		PreferredSources: []string{"xhx", "cn", "global"},
	}
	p := mappingRouter(live)
	assertCandidates(t, p.routeCandidates("xhx:sn-deepseek-v4-1-flash-1214", live), []string{
		"xhx/sn-deepseek-v4-1-flash-1214",
	})
}

// 多候选同来源按书写顺序尝试；跨来源按来源优先级排序。
func TestRouteCandidatesSameSourceOrder(t *testing.T) {
	live := livecfg.Snapshot{
		BareModelIDs:     true,
		XHXStripSN:       true,
		PreferredSources: []string{"xhx", "cn", "global"},
	}
	p := mappingRouter(live)
	assertCandidates(t, p.routeCandidates("a|xhx:m1|xhx:m2|cn:m3", live), []string{
		"xhx/m1", "xhx/m2", "cn/m3", "cn/a", "global/a",
	})
}

// failoverRecorder：4xx/5xx 回退，2xx 提交且只提交一次。
func TestFailoverRecorder(t *testing.T) {
	rec := &failoverRecorder{ResponseWriter: httptest.NewRecorder()}
	rec.WriteHeader(http.StatusBadRequest)
	_, _ = rec.Write([]byte(`{"error":"bad"}`))
	if !rec.shouldFailover() {
		t.Fatal("400 应触发回退")
	}
	ok := &failoverRecorder{ResponseWriter: httptest.NewRecorder()}
	_, _ = ok.Write([]byte(`{"ok":true}`))
	if ok.shouldFailover() || ok.status != http.StatusOK {
		t.Fatalf("200 应视为成功，status=%d", ok.status)
	}
	ok.commit()
	if ok.ResponseWriter.(*httptest.ResponseRecorder).Body.String() != `{"ok":true}` {
		t.Fatal("commit 未写出成功响应")
	}
	if !bytes.Equal([]byte(`{"ok":true}`), ok.buf.Bytes()) {
		t.Fatal("缓存响应体不一致")
	}
}
