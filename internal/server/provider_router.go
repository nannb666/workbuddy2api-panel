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
		body, err := io.ReadAll(io.LimitReader(r.Body, p.Main.loadLive().MaxPayloadBytes+1))
		if err == nil {
			var peek struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(body, &peek)
			if strings.HasPrefix(peek.Model, p.XHXPrefix) {
				body = replaceTopLevelModel(body, strings.TrimPrefix(peek.Model, p.XHXPrefix))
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
	out := p.Main.modelList()
	for _, m := range p.XHX.Models() {
		id, _ := m["id"].(string)
		id = strings.TrimPrefix(id, "cn:")
		m["id"] = p.XHXPrefix + id
		m["owned_by"] = "xiaohuanxiong"
		out = append(out, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": out})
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
