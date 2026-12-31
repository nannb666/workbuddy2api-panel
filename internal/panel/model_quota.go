package panel

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// modelQuotaAccount 一个账号的模型额度快照（给面板额度弹窗/侧边栏用）。
// 与账号总体积分 credits 是两套维度：这里只是「该账号×该模型」的 24h 滚动配额。
type modelQuotaAccount struct {
	UID      string                `json:"uid"`
	Nickname string                `json:"nickname"`
	Realm    string                `json:"realm,omitempty"`
	Disabled bool                  `json:"disabled"`
	Paused   bool                  `json:"paused,omitempty"`
	Models   []upstream.ModelQuota `json:"models"`
	Error    string                `json:"error,omitempty"`
}

// accountModelQuota GET /panel/api/accounts/{uid}/model_quota
// 按账号实时查询官方模型额度（每次调用都打官方模型目录 + rate-limit/progress，不缓存）。
func (p *Panel) accountModelQuota(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	if p.cfg.Pool == nil || p.cfg.Upstream == nil {
		writeErr(w, http.StatusNotImplemented, "model quota unavailable")
		return
	}
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	rows, err := p.cfg.Upstream.ModelQuotas(ctx, a)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "model quota: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"uid":        uid,
		"nickname":   a.NicknameValue(),
		"realm":      a.Realm(),
		"models":     rows,
		"checked_at": time.Now().Unix(),
	})
}

// modelQuotas GET /panel/api/model_quotas
// 全账号实时查询模型额度（侧边栏「模型额度」页用）。每个账号的官方接口请求并发执行；
// 单号失败不影响其它号，该号返回 error 字段。
func (p *Panel) modelQuotas(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Pool == nil || p.cfg.Upstream == nil {
		writeErr(w, http.StatusNotImplemented, "model quota unavailable")
		return
	}
	statuses := p.cfg.Pool.List()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	out := make([]modelQuotaAccount, len(statuses))
	var wg sync.WaitGroup
	for i := range statuses {
		s := statuses[i]
		out[i] = modelQuotaAccount{
			UID:      s.UID,
			Nickname: s.Nickname,
			Realm:    s.Realm,
			Disabled: s.Disabled,
			Paused:   s.Paused,
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			a := p.cfg.Pool.AuthByUID(statuses[i].UID)
			if a == nil {
				out[i].Error = "account not found"
				return
			}
			rows, err := p.cfg.Upstream.ModelQuotas(ctx, a)
			if err != nil {
				out[i].Error = err.Error()
				return
			}
			out[i].Models = rows
		}(i)
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"accounts":   out,
		"checked_at": time.Now().Unix(),
	})
}
