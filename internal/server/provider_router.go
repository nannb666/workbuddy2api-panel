// provider_router.go 同端口第二 provider（小浣熊）分流：
//   - /xhx/...               → 小浣熊独立 handler（StripPrefix）
//   - /v1/models             → WorkBuddy + xhx: 前缀小浣熊模型合并
//   - /v1/chat/completions   → model 带 xhx: 前缀走小浣熊（去前缀后转发）
//   - 其余                   → 原 WorkBuddy Handler 原样
//
// 不把 xhx 塞进 WorkBuddy 的 realm 体系，避免改动 100+ 处 cn/global 逻辑。
package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	xhxserver "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/server"
)

// ProviderRouter 包装 WorkBuddy handler 与小浣熊 handler。
type ProviderRouter struct {
	Main      *Handler
	XHX       *xhxserver.Handler
	XHXPrefix string // 默认 "xhx:"
}

// 裸 ID / strip_sn 开关决定映射候选的默认来源写法：
//   - 裸 ID 开启时，WorkBuddy 内部不接受 cn:/global: 前缀，裸候选按 preferred_sources
//     依次尝试 cn/global；小浣熊裸候选在 strip_sn 开启时按目录原样 + sn- 兜底解析。
//   - 裸 ID 关闭时，裸候选按来源优先级尝试 cn:/global:/xhx:，显式前缀只走指定来源。
//
// 同一来源的多个候选名也按 | 先后顺序尝试，任一候选成功即返回，不再继续。
type mappedCandidate struct {
	Source string // "cn" / "global" / "xhx"
	Model  string // 发给对应来源的 model（已剥掉来源前缀、已按裸 ID 口径处理）
}

// routeCandidates 把一条映射值展开成按来源优先级与候选顺序排列的试错列表。
// 映射值语法：`a|cn:b|xhx:c`，每段可带 cn:/global:/xhx: 前缀，也可裸写。
func (p *ProviderRouter) routeCandidates(mapped string, live livecfg.Snapshot) []mappedCandidate {
	order := p.preferredSourceOrder(live)
	var raw []struct {
		source string
		model  string
	}
	for _, part := range strings.Split(mapped, "|") {
		c := strings.TrimSpace(part)
		if c == "" {
			continue
		}
		src := ""
		if idx := strings.IndexByte(c, ':'); idx > 0 {
			prefix := c[:idx]
			if prefix == "cn" || prefix == "global" || prefix == "xhx" {
				src = prefix
				c = strings.TrimSpace(c[idx+1:])
			}
		}
		if c == "" {
			continue
		}
		raw = append(raw, struct{ source, model string }{src, c})
	}
	// 显式来源按 preferred_sources 排序、同来源保持书写顺序；
	// 裸候选在轮到对应来源时只展开一次（按书写顺序尝试），
	// 避免每个裸候选都把三个来源重复排一遍。
	var out []mappedCandidate
	for _, src := range order {
		var explicit, bare []string
		for _, r := range raw {
			if r.source == src {
				explicit = append(explicit, r.model)
			} else if r.source == "" && p.sourceSupportsModel(src, r.model, live) {
				bare = append(bare, r.model)
			}
		}
		seen := map[string]bool{}
		for _, model := range append(explicit, bare...) {
			if src == "cn" || src == "global" {
				model = p.wireModel(src, model, live)
			}
			if seen[model] {
				continue
			}
			seen[model] = true
			out = append(out, mappedCandidate{Source: src, Model: model})
		}
	}
	// 兜底：显式写了不在 order 里的来源（理论上 normalize 已补齐三来源），仍允许尝试。
	for _, r := range raw {
		if r.source == "" {
			continue
		}
		want := r.model
		if r.source == "cn" || r.source == "global" {
			want = p.wireModel(r.source, want, live)
		}
		found := false
		for _, c := range out {
			if c.Source == r.source && c.Model == want {
				found = true
				break
			}
		}
		if !found {
			out = append(out, mappedCandidate{Source: r.source, Model: want})
		}
	}
	return out
}

// sourceSupportsModel 判断裸候选名在指定来源是否可服务（用于裸候选的自动归属）。
func (p *ProviderRouter) sourceSupportsModel(src, model string, live livecfg.Snapshot) bool {
	switch src {
	case "xhx":
		if p.XHX == nil {
			return false
		}
		return p.XHX.HasModel(model)
	case "cn", "global":
		if p.Main == nil || p.Main.cfg.Pool == nil || p.Main.cfg.Upstream == nil {
			return true
		}
		// 裸 ID 模式下 main 不接受域前缀，去掉前缀后用目录判定。
		bare := strings.TrimPrefix(strings.TrimPrefix(model, "cn:"), "global:")
		return p.wbHasModelRealm(src, bare)
	}
	return false
}

// failoverRecorder 捕获一次转发尝试是否失败（用于映射候选按优先级回退）。
type failoverRecorder struct {
	http.ResponseWriter
	buf     bytes.Buffer
	status  int
	written bool
}

func (f *failoverRecorder) WriteHeader(code int) {
	if f.written {
		return
	}
	f.status = code
	f.written = true
}
func (f *failoverRecorder) Write(b []byte) (int, error) {
	if !f.written {
		f.status = http.StatusOK
		f.written = true
	}
	return f.buf.Write(b)
}
func (f *failoverRecorder) Flush() {}

// shouldFailover 判断一次尝试是否值得换下一个候选：
// 4xx/5xx 均回退（含裸 ID 模式 400、模型不存在 404、上游失败），
// 仅 2xx/3xx 视为成功；这样用户改优先级后不会再卡在首个来源。
func (f *failoverRecorder) shouldFailover() bool {
	return f.status >= 400 || f.status == 0
}

func (f *failoverRecorder) commit() {
	if f.written {
		f.ResponseWriter.WriteHeader(f.status)
	}
	_, _ = f.ResponseWriter.Write(f.buf.Bytes())
}

func (p *ProviderRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.XHX != nil && strings.HasPrefix(r.URL.Path, "/xhx/") {
		r2 := r.Clone(r.Context())
		r2.URL.Path = strings.TrimPrefix(r.URL.Path, "/xhx")
		if r2.URL.Path == "" {
			r2.URL.Path = "/"
		}
		p.XHX.ServeHTTP(w, r2)
		return
	}
	if p.XHX != nil && r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
		p.Main.withAuth(p.modelsMerged)(w, r)
		return
	}
	if p.XHX != nil && r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions" {
		live := p.Main.loadLive()
		body, err := io.ReadAll(io.LimitReader(r.Body, live.MaxPayloadBytes+1))
		if err == nil {
			var peek struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(body, &peek)
			model := strings.TrimSpace(peek.Model)
			var candidates []mappedCandidate
			if mapped := strings.TrimSpace(live.ModelMapping[model]); mapped != "" {
				candidates = p.routeCandidates(mapped, live)
			} else {
				// 无映射：按裸名来源优先级依次尝试（与 /v1/models 顺序一致）。
				for _, src := range p.preferredSourceOrder(live) {
					if p.sourceSupportsModel(src, model, live) {
						candidates = append(candidates, mappedCandidate{Source: src, Model: p.wireModel(src, model, live)})
					}
				}
			}
			if len(candidates) > 0 {
				var last *failoverRecorder
				for _, c := range candidates {
					rec := &failoverRecorder{ResponseWriter: w}
					attemptBody := replaceTopLevelModel(body, c.Model)
					r2 := r.Clone(r.Context())
					r2.Body = io.NopCloser(bytes.NewReader(attemptBody))
					r2.ContentLength = int64(len(attemptBody))
					if c.Source == "xhx" {
						p.XHX.ServeHTTP(rec, r2)
					} else {
						p.Main.ServeHTTP(rec, r2)
					}
					last = rec
					if !rec.shouldFailover() {
						rec.commit()
						return
					}
				}
				// 所有候选都失败：回写最后一个错误，避免吞掉上游细节。
				last.commit()
				return
			}
			// 无候选可试（例如显式带域前缀但非裸名模式）：交回原 handler 按原语义处理。
			r.Body = io.NopCloser(bytes.NewReader(body))
		} else {
			// 读失败就交回原 handler 按原语义处理（可能 body 已部分读走，直接报错）。
			http.Error(w, "read body: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	p.Main.ServeHTTP(w, r)
}

// wireModel 把候选模型名调整为发给对应来源时使用的字段值。
func (p *ProviderRouter) wireModel(src, model string, live livecfg.Snapshot) string {
	if src == "cn" || src == "global" {
		if !live.BareModelIDs {
			return src + ":" + strings.TrimPrefix(strings.TrimPrefix(model, "cn:"), "global:")
		}
		return strings.TrimPrefix(strings.TrimPrefix(model, "cn:"), "global:")
	}
	return strings.TrimPrefix(model, p.XHXPrefix)
}

func (p *ProviderRouter) modelsMerged(w http.ResponseWriter, r *http.Request) {
	live := p.Main.loadLive()
	wer := p.Main.modelList()
	xer := p.XHX.Models()
	if !live.BareModelIDs {
		for _, m := range xer {
			id, _ := m["id"].(string)
			m["id"] = p.XHXPrefix + strings.TrimPrefix(id, "cn:")
			m["owned_by"] = "xiaohuanxiong"
			wer = append(wer, m)
		}
		wer = addModelAliases(wer, live)
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": wer})
		return
	}
	// 裸 ID 模式：先选首选来源，再用另一个来源补独有模型，同名去重。
	if p.sourceBeforeXHX(live) {
		out := make([]map[string]any, 0, len(wer)+len(xer))
		seen := map[string]bool{}
		for _, m := range xer {
			id, _ := m["id"].(string)
			id = strings.TrimPrefix(id, "cn:")
			m["id"] = id
			m["owned_by"] = "xiaohuanxiong"
			out = append(out, m)
			seen[id] = true
		}
		for _, m := range wer {
			id, _ := m["id"].(string)
			if !seen[id] {
				out = append(out, m)
			}
		}
		out = addModelAliases(out, live)
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": out})
		return
	}
	seen := map[string]bool{}
	for _, m := range wer {
		if id, ok := m["id"].(string); ok {
			seen[id] = true
		}
	}
	for _, m := range xer {
		id, _ := m["id"].(string)
		id = strings.TrimPrefix(id, "cn:")
		m["id"] = id
		m["owned_by"] = "xiaohuanxiong"
		if !seen[id] {
			wer = append(wer, m)
			seen[id] = true
		}
	}
	wer = addModelAliases(wer, live)
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": wer})
}

// addModelAliases 把 models.model_mapping 的别名补进 /v1/models（复制目标的展示字段）。
func addModelAliases(out []map[string]any, live livecfg.Snapshot) []map[string]any {
	if len(live.ModelMapping) == 0 {
		return out
	}
	byID := map[string]map[string]any{}
	seen := map[string]bool{}
	for _, m := range out {
		if id, _ := m["id"].(string); id != "" {
			seen[id] = true
			byID[id] = m
		}
	}
	for from, to := range live.ModelMapping {
		if from == "" || seen[from] {
			continue
		}
		to = strings.TrimSpace(strings.Split(to, "|")[0])
		to = strings.TrimPrefix(to, "xhx:")
		to = strings.TrimPrefix(to, "cn:")
		to = strings.TrimPrefix(to, "global:")
		if src := byID[to]; src != nil {
			cp := map[string]any{}
			for k, v := range src {
				cp[k] = v
			}
			cp["id"] = from
			if _, ok := cp["owned_by"]; !ok {
				cp["owned_by"] = "model-mapping"
			}
			out = append(out, cp)
			seen[from] = true
		} else {
			out = append(out, map[string]any{"id": from, "object": "model", "owned_by": "model-mapping"})
			seen[from] = true
		}
	}
	return out
}

func (p *ProviderRouter) preferredSourceOrder(live livecfg.Snapshot) []string {
	if len(live.PreferredSources) > 0 {
		return live.PreferredSources
	}
	return []string{live.PreferredRealm, "global", "xhx"}
}
func (p *ProviderRouter) sourceBeforeXHX(live livecfg.Snapshot) bool {
	order := p.preferredSourceOrder(live)
	for _, s := range order {
		if s == "xhx" {
			return true
		}
		if s == "cn" || s == "global" {
			return false
		}
	}
	return false
}
func (p *ProviderRouter) wbHasModelRealm(realm, model string) bool {
	if realm == "global" {
		ids, _ := p.Main.fetchGlobalModels()
		for _, id := range ids {
			if id == model {
				return true
			}
		}
		return false
	}
	for _, mi := range p.Main.fetchDynamicModels() {
		if mi.ID == model {
			return true
		}
	}
	return false
}

// wbHasModel 报告裸模型名是否在 WorkBuddy 对外模型表里。
func (p *ProviderRouter) wbHasModel(model string) bool {
	for _, m := range p.Main.modelList() {
		if id, _ := m["id"].(string); id == model || strings.TrimPrefix(id, "cn:") == model || strings.TrimPrefix(id, "global:") == model {
			return true
		}
	}
	return false
}

// replaceTopLevelModel 只改顶层 model 字段，其余 RawMessage 原样保留。
func replaceTopLevelModel(body []byte, model string) []byte {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return body
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return body
	}
	obj["model"] = raw
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}
