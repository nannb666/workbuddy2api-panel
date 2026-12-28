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
			if mapped := strings.TrimSpace(live.ModelMapping[model]); mapped != "" {
				model = p.pickMappedModel(mapped, live) // 模型映射：请求名 → 上游模型名（可带 cn:/global:/xhx:，| 多候选按来源优先级）
			}
			toXHX := false
			if strings.HasPrefix(model, p.XHXPrefix) {
				model = strings.TrimPrefix(model, p.XHXPrefix)
				toXHX = true
			} else if strings.HasPrefix(model, "cn:") || strings.HasPrefix(model, "global:") {
				body = replaceTopLevelModel(body, model)
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
				p.Main.ServeHTTP(w, r)
				return
			} else if live.BareModelIDs {
				toXHX = p.pickBareSource(model, live)
			}
			if toXHX {
				body = replaceTopLevelModel(body, model)
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
				p.XHX.ServeHTTP(w, r)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		} else {
			// 读失败就交回原 handler 按原语义处理（可能 body 已部分读走，直接报错）。
			http.Error(w, "read body: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	p.Main.ServeHTTP(w, r)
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

// pickBareSource 按 models.preferred_sources 的顺序选一个能服务该裸模型名的来源。
// pickMappedModel 解析模型映射值；`a|cn:b` 表示按 preferred_sources 顺序挑首个可服务候选。
func (p *ProviderRouter) pickMappedModel(mapped string, live livecfg.Snapshot) string {
	parts := strings.Split(mapped, "|")
	if len(parts) == 1 {
		return strings.TrimSpace(mapped)
	}
	for _, src := range p.preferredSourceOrder(live) {
		for _, raw := range parts {
			c := strings.TrimSpace(raw)
			switch src {
			case "xhx":
				if strings.HasPrefix(c, "xhx:") && p.XHX.HasModel(strings.TrimPrefix(c, "xhx:")) {
					return c
				}
				if !strings.Contains(c, ":") && p.XHX.HasModel(c) {
					return c
				}
			case "cn", "global":
				if strings.HasPrefix(c, src+":") && p.wbHasModelRealm(src, strings.TrimPrefix(c, src+":")) {
					return c
				}
				if !strings.Contains(c, ":") && p.wbHasModelRealm(src, c) {
					return c
				}
			}
		}
	}
	return strings.TrimSpace(parts[0])
}

func (p *ProviderRouter) pickBareSource(model string, live livecfg.Snapshot) bool {
	for _, src := range p.preferredSourceOrder(live) {
		switch src {
		case "xhx":
			if p.XHX.HasModel(model) {
				return true
			}
		case "cn", "global":
			if p.wbHasModelRealm(src, model) {
				return false
			}
		}
	}
	return false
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
