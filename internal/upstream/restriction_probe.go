// restriction_probe.go 账号级 11140 风控限制探针（不触发模型生成、不消耗积分）。
//
// 上游对账号的风控校验发生在模型校验之前：给 chat/completions 发一个「无效模型名」
// 的最小请求（上游只接受 stream:true）——
//   - 被 11140 限制的账号：403 + {"code":11140,"msg":"request illegal"}（或风控文书）
//   - 健康账号：400 + {"code":11102,"msg":"model [...] service info not found"}
//
// 健康账号在模型校验处即止，不进入生成、不扣积分；受限账号直接回 11140。
// 这样无需真实发一条对话就能探出账号是否被 11140 限制。
package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/session"
)

// restrictionProbeModel 探针使用的无效模型名（必然触发 11102，不会命中任何真实模型）。
const restrictionProbeModel = "__wb_restriction_probe_invalid_model__"

// restrictionProbeTimeout 探针整体超时。
const restrictionProbeTimeout = 20 * time.Second

// ProbeAccountRestriction 探测账号是否被上游 11140 风控限制。
//
// 返回：
//   - restricted=true：上游回 11140（request illegal / unusual activity 等限制文书）
//   - restricted=false 且 err==nil：未受限（通常为 11102 模型不存在）
//   - err!=nil：网络/传输错误，无判词
func (c *Client) ProbeAccountRestriction(a *auth.Auth) (restricted bool, status int, body string, err error) {
	if c == nil || a == nil {
		return false, 0, "", nil
	}
	payload, _ := json.Marshal(map[string]any{
		"model":      restrictionProbeModel,
		"messages":   []any{map[string]any{"role": "user", "content": ""}},
		"stream":     true,
		"max_tokens": 1,
	})
	meta := ChatMeta{
		ConversationID:        session.NewMessageID(),
		ConversationRequestID: session.NewMessageID(),
	}
	meta.TraceID = meta.ConversationRequestID
	prepared := c.prepareBody(payload, a.Realm(), a.UID, meta.ConversationID, meta.ConversationRequestID)
	if c.globalOn(a) {
		prepared = ensureConsoleSystem(prepared)
	}
	endpoint := c.chatBase(a) + chatCompletionsPath
	req, rerr := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(prepared))
	if rerr != nil {
		return false, 0, "", rerr
	}
	ctx, cancel := context.WithTimeout(context.Background(), restrictionProbeTimeout)
	defer cancel()
	req = req.WithContext(ctx)
	c.ChatHeaders(req, a, "", meta)
	resp, _, derr := c.doRoute(req, a, true)
	if derr != nil {
		return false, 0, "", derr
	}
	defer resp.Body.Close()
	raw, readErr := readDecodedBody(resp, 1<<20)
	if readErr != nil {
		return false, resp.StatusCode, "", readErr
	}
	body = string(raw)
	status = resp.StatusCode
	if IsAccountRestricted(body) || IsRestricted(body) {
		return true, status, body, nil
	}
	return false, status, body, nil
}
