package upstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// ModelQuota 是官方 /v2/chat/rate-limit/progress 的一条模型配额记录。
// Percent 是「已用百分比」（0~100），RemainPercent 是界面要显示的剩余百分比。
// ResetAt 是这轮 24 小时滚动窗口的 reset 时间（Unix 秒）。
type ModelQuota struct {
	Model         string   `json:"model"`
	Percent       int      `json:"percent"`
	RemainPercent int      `json:"remain_percent"`
	ResetAt       int64    `json:"reset_at"`
	Status        string   `json:"status,omitempty"`
	SharedModels  []string `json:"shared_models,omitempty"`
}

const modelQuotaBatchSize = 20

// 官方「模型目录 / 配额进度」两个接口。模型目录必填，进度接口一次只接受 1-20 个模型。
// 模型目录按 realm 分路径：CN 用 /v2；国际版 /v2 会 404，必须用 /console。
const (
	modelQuotaCatalogPath         = "/v2/enterprises/personal/models"
	modelQuotaCatalogFallbackPath = "/console/enterprises/personal/models"
	modelQuotaProgressPath        = "/v2/chat/rate-limit/progress"
)

// modelQuotaCatalogCandidates 返回模型目录的尝试顺序：
// global → /console 优先（实测 global /v2 为 404 Route Not Found）；
// CN → /v2 优先，/console 作兜底。
func modelQuotaCatalogCandidates(a *auth.Auth) []string {
	if a != nil && a.Realm() == "global" {
		return []string{modelQuotaCatalogFallbackPath, modelQuotaCatalogPath}
	}
	return []string{modelQuotaCatalogPath, modelQuotaCatalogFallbackPath}
}

// ModelQuotas 实时查询单个账号的模型额度（不使用缓存）。
//
// 官方接口拆分在两端：先按 realm 读模型目录（CN 用 /v2，国际版用 /console）拿该号
// 全部模型 id，再按 20 个一批 POST 到 rate-limit/progress。只有真正带 quota 的模型
// 才会出现在返回里（CN 实测通常是 deepseek-v4.1-flash、hy4.1-flash；global 返回的
// 模型与 shared_models 以该号实际响应为准）。
func (c *Client) ModelQuotas(ctx context.Context, a *auth.Auth) ([]ModelQuota, error) {
	if c == nil || a == nil {
		return nil, fmt.Errorf("model quotas: nil client/auth")
	}
	ids, err := c.modelQuotaModelIDs(ctx, a)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("model quotas: empty model catalog")
	}
	out := make([]ModelQuota, 0, 4)
	for i := 0; i < len(ids); i += modelQuotaBatchSize {
		end := i + modelQuotaBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		rows, err := c.modelQuotaBatch(ctx, a, ids[i:end])
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}

// modelQuotaModelIDs 读该账号的模型目录，返回 data.models[].id。
// 目录路径按 realm 探测：global 优先 /console（/v2 在 global 是 404 Route Not Found），
// CN 优先 /v2，失败再回落另一条路径。
func (c *Client) modelQuotaModelIDs(ctx context.Context, a *auth.Auth) ([]string, error) {
	var lastErr error
	for _, path := range modelQuotaCatalogCandidates(a) {
		data, err := c.modelQuotaRequest(ctx, a, http.MethodGet, path, nil)
		if err != nil {
			lastErr = err
			continue
		}
		var cat struct {
			Models []struct {
				ID string `json:"id"`
			} `json:"models"`
		}
		if err := json.Unmarshal(data, &cat); err != nil {
			lastErr = fmt.Errorf("model quota catalog parse: %w", err)
			continue
		}
		ids := make([]string, 0, len(cat.Models))
		seen := make(map[string]bool, len(cat.Models))
		for _, m := range cat.Models {
			id := strings.TrimSpace(m.ID)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if len(ids) > 0 {
			return ids, nil
		}
		lastErr = fmt.Errorf("model quota catalog empty")
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("model quota catalog unavailable")
	}
	return nil, lastErr
}

func (c *Client) modelQuotaBatch(ctx context.Context, a *auth.Auth, ids []string) ([]ModelQuota, error) {
	body, _ := json.Marshal(map[string]any{"models": ids})
	data, err := c.modelQuotaRequest(ctx, a, http.MethodPost, modelQuotaProgressPath, body)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Models []struct {
			Model        string          `json:"model"`
			Percent      int             `json:"percent"`
			ResetAt      json.RawMessage `json:"reset_at"`
			Status       string          `json:"status"`
			SharedModels []string        `json:"shared_models"`
		} `json:"models"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("model quota progress parse: %w", err)
	}
	out := make([]ModelQuota, 0, len(resp.Models))
	for _, r := range resp.Models {
		m := ModelQuota{
			Model:         r.Model,
			Percent:       r.Percent,
			RemainPercent: 100 - r.Percent,
			ResetAt:       modelQuotaResetUnix(r.ResetAt),
			Status:        r.Status,
			SharedModels:  r.SharedModels,
		}
		if m.Percent < 0 {
			m.Percent = 0
			m.RemainPercent = 100
		}
		if m.Percent > 100 {
			m.Percent = 100
			m.RemainPercent = 0
		}
		// global 的 progress 接口会把本次查询的无配额模型也带回来（percent=0、
		// reset_at 缺失、status=normal）。这些不是真实额度，不展示成「剩余 100%」。
		if m.ResetAt == 0 && m.Percent == 0 && m.Status == "normal" {
			continue
		}
		out = append(out, m)
	}
	return out, nil
}

func modelQuotaResetUnix(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return v
		}
	}
	return 0
}

// modelQuotaRequest 发一次带账号鉴权的官方 API 请求并解 code/data 信封。
// 复用 doJSON：它已经处理代理路由、非 2xx 和业务 code != 0。
func (c *Client) modelQuotaRequest(ctx context.Context, a *auth.Auth, method, path string, body []byte) (json.RawMessage, error) {
	var rdr *bytes.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.chatBase(a)+path, rdr)
	if err != nil {
		return nil, err
	}
	c.CommonHeaders(req, a)
	req.Header.Set("Authorization", "Bearer "+a.AccessTokenValue())
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	if d := a.DomainValue(); d != "" {
		req.Header.Set("X-Domain", d)
	}
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	return c.doJSON(req, a)
}
