// xhx.go 小浣熊 provider 的面板接口（账号池 tab、单号操作、导入）。
package panel

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	xhxauth "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
	xhxpool "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/pool"
	xhxreqlog "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/reqlog"
	xhxscheduler "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/scheduler"
	xhxserver "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/server"
	xhxsession "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/session"
	xhxupstream "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/upstream"
	xhxusage "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/usage"
)

// SetXHXRuntime 注入小浣熊运行态并注册其面板路由（在 Panel.New 之后、服务启动之前调用）。
func (p *Panel) SetXHXRuntime(pool *xhxpool.Pool, up *xhxupstream.Client, sch *xhxscheduler.Scheduler, h *xhxserver.Handler, authDir string, usage *xhxusage.Recorder, rlog *xhxreqlog.Recorder, sess *xhxsession.Router) {
	p.cfg.XHXStickyCount = func() int {
		if sess == nil {
			return 0
		}
		return sess.Count()
	}
	p.cfg.XHXPool, p.cfg.XHXUpstream, p.cfg.XHXScheduler, p.cfg.XHXHandler, p.cfg.XHXAuthDir, p.cfg.XHXUsage, p.cfg.XHXRequestLog = pool, up, sch, h, authDir, usage, rlog
	p.mux.HandleFunc("GET /panel/api/xhx/login/url", p.withAuth(p.xhxLoginURL))
	p.mux.HandleFunc("GET /panel/api/xhx/overview", p.withAuth(p.xhxOverview))
	p.mux.HandleFunc("GET /panel/api/xhx/models", p.withAuth(p.xhxModels))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/import", p.withAuth(p.xhxAccountImport))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/checkin", p.withAuth(p.xhxAccountCheckin))
	p.mux.HandleFunc("PUT /panel/api/xhx/accounts/{uid}/concurrency", p.withAuth(p.xhxAccountConcurrency))
	p.mux.HandleFunc("PUT /panel/api/xhx/accounts/{uid}/priority", p.withAuth(p.xhxAccountPriority))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/bind_device", p.withAuth(p.xhxAccountBindDevice))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/balance", p.withAuth(p.xhxAccountBalance))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/keepalive", p.withAuth(p.xhxAccountKeepalive))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/disable", p.withAuth(p.xhxAccountDisable))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/pause", p.withAuth(p.xhxAccountPause))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/resume", p.withAuth(p.xhxAccountResume))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/enable", p.withAuth(p.xhxAccountEnable))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/remove", p.withAuth(p.xhxAccountRemove))
}

type xhxTokenUsageView struct {
	RequestCount        int64   `json:"request_count"`
	TotalTokens         int64   `json:"total_tokens"`
	LastLatencyMs       int64   `json:"last_latency_ms,omitempty"`
	LastTokensPerSecond float64 `json:"last_tokens_per_second,omitempty"`
}

type xhxAccountView struct {
	xhxpool.Status
	SuccessCount int64              `json:"success_count"`
	ErrTotal     int64              `json:"err_total"`
	LastSuccess  time.Time          `json:"last_success,omitempty"`
	TokenUsage   *xhxTokenUsageView `json:"token_usage,omitempty"`
}

func (p *Panel) xhxOverview(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	list := p.cfg.XHXPool.List()
	total := len(list)
	healthy, cooling, disabled, paused, concurrencyUsed, concurrencyLimit := 0, 0, 0, 0, 0, 0
	var creditsAvailable, creditsAvailableTotal int64
	for _, st := range list {
		if st.Disabled {
			disabled++
		} else if st.Paused {
			paused++
		} else if st.Cooling {
			cooling++
		} else {
			healthy++
			concurrencyUsed += st.Concurrency
			concurrencyLimit += st.ConcurrencyLimit
			creditsAvailable += st.Credits
			if st.CreditsTotal > 0 {
				creditsAvailableTotal += st.CreditsTotal
			}
		}
	}
	var rpm, tpm int64
	if p.cfg.XHXUsage != nil {
		rpm, tpm = p.cfg.XHXUsage.Performance5m()
	}
	sticky := 0
	if p.cfg.XHXStickyCount != nil {
		sticky = p.cfg.XHXStickyCount()
	}
	// 账号级成功/失败/请求/Token：xhxusage 的 by_account 聚合按账号带出；没有记录的号保持 0。
	views := make([]xhxAccountView, 0, len(list))
	byUID := map[string]xhxusage.KeyedAgg{}
	if p.cfg.XHXUsage != nil {
		for _, a := range p.cfg.XHXUsage.Snapshot(0, nil).ByAccount {
			byUID[a.Key] = a
		}
	}
	for _, st := range list {
		v := xhxAccountView{Status: st}
		if a, ok := byUID[st.UID]; ok {
			agg := a.Agg
			if a.Life != nil {
				agg = *a.Life
			}
			v.SuccessCount = agg.Requests - agg.Errors
			if v.SuccessCount < 0 {
				v.SuccessCount = 0
			}
			v.ErrTotal = agg.Errors
			v.LastSuccess = a.LastOK
			v.TokenUsage = &xhxTokenUsageView{
				RequestCount: agg.Requests, TotalTokens: agg.TotalTokens,
				LastLatencyMs: int64(agg.AvgLatencyMs), LastTokensPerSecond: agg.AvgTPS,
			}
		}
		views = append(views, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": p.cfg.Version, "total": total, "healthy": healthy, "cooling": cooling,
		"disabled": disabled, "paused": paused, "concurrency_used": concurrencyUsed,
		"concurrency_limit": concurrencyLimit, "rpm": rpm, "tpm": tpm,
		"credits_available": creditsAvailable, "credits_available_total": creditsAvailableTotal,
		"accounts": views, "account_sort": p.AccountSort(), "sticky_sessions": sticky,
	})
}

func (p *Panel) xhxModels(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXHandler == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": p.cfg.XHXHandler.Models()})
}

func (p *Panel) xhxAccountCheckin(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXScheduler == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 scheduler 未启用")
		return
	}
	res, err := p.cfg.XHXScheduler.CheckinUID(r.PathValue("uid"))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (p *Panel) xhxAccountBindDevice(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXUpstream == nil || p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	uid := r.PathValue("uid")
	a := p.cfg.XHXPool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	if _, err := p.cfg.XHXUpstream.BindDevice(r.Context(), a); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.SaveAtomic(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "device_bound": a.DeviceBound, "client_device_id": a.ClientDeviceID})
}

func (p *Panel) xhxAccountBalance(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXUpstream == nil || p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	uid := r.PathValue("uid")
	a := p.cfg.XHXPool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	u, err := p.cfg.XHXUpstream.UserEntUsageDetailWithExpiry(a)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	p.cfg.XHXPool.SetBalance(uid, xhxpool.Balance{Unit: u.Unit, Remain: u.Remain, Total: u.Total, UsedUSD: u.UsedUSD, LimitUSD: u.LimitUSD}, u.Expire)
	p.cfg.XHXPool.SetExpireCredits(uid, u.ExpirePoints)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "remain": u.Remain, "total": u.Total, "expire": u.Expire})
}

func (p *Panel) xhxAccountDisable(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	p.cfg.XHXPool.Disable(r.PathValue("uid"), "manual disabled")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Panel) xhxAccountEnable(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	p.cfg.XHXPool.Enable(r.PathValue("uid"))
	p.cfg.XHXPool.ClearCooldown(r.PathValue("uid"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Panel) xhxAccountRemove(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	if _, ok := p.cfg.XHXPool.Remove(r.PathValue("uid")); !ok {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// xhxAccountImport 接收面板粘贴：账号 JSON / 裸 access_token / office-raccoon 回调链接。
func (p *Panel) xhxAccountImport(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXUpstream == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid body")
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" {
		writeErr(w, http.StatusBadRequest, "empty text")
		return
	}
	payload := map[string]any{}
	if strings.HasPrefix(text, "{") {
		_ = json.Unmarshal([]byte(text), &payload)
		if f, _ := payload["format"].(string); f == "agent2api-account" {
			e, err := parseXHXAgent2APIAccount([]byte(text))
			if err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
			if err := p.importXHXOne(e); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": e.xhx.UID, "nickname": e.xhx.Nickname})
			return
		}
	}
	switch {
	case strings.HasPrefix(text, "{"):
		// 其它账号 JSON 交给 PrepareAccount（accessToken / access_token / 授权码）
	case strings.HasPrefix(text, "office-raccoon://"), strings.HasPrefix(text, "http://"), strings.HasPrefix(text, "https://"):
		payload["callback"] = text
	default:
		payload["access_token"] = text
	}
	creds, err := p.cfg.XHXUpstream.PrepareAccount(r.Context(), payload, "")
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if creds.UID == "" {
		writeErr(w, http.StatusBadGateway, "upstream returned empty uid")
		return
	}
	creds.FilePath = filepath.Join(p.cfg.XHXAuthDir, xhxauth.FileNameFor(creds.UID))
	if err := creds.SaveAtomic(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	p.cfg.XHXPool.Add(creds)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "uid": creds.UID, "nickname": creds.Nickname})
}

// xhxNow 让 tests/响应时间字段不至于依赖调用点。
func xhxNow() time.Time { return time.Now() }

func (p *Panel) xhxAccountConcurrency(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	var body struct {
		Concurrency int `json:"concurrency"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	// 与 WorkBuddy accountConcurrency 同输入格式、同 0..64 范围。
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid concurrency body")
		return
	}
	if body.Concurrency < 0 || body.Concurrency > 64 {
		writeErr(w, http.StatusBadRequest, "concurrency must be 0-64")
		return
	}
	if !p.cfg.XHXPool.SetAccountConcurrency(r.PathValue("uid"), body.Concurrency) {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	cur, lim, _ := p.cfg.XHXPool.AccountConcurrency(r.PathValue("uid"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "concurrency": cur, "limit": lim})
}

func (p *Panel) xhxAccountPriority(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	var body struct {
		Priority int `json:"priority"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid priority body")
		return
	}
	if body.Priority < 0 || body.Priority > 9999 {
		writeErr(w, http.StatusBadRequest, "priority must be 0-9999")
		return
	}
	if !p.cfg.XHXPool.SetAccountPriority(r.PathValue("uid"), body.Priority) {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	cur, _ := p.cfg.XHXPool.AccountPriority(r.PathValue("uid"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "priority": cur})
}

// xhxPackages 返回小浣熊账号的积分包构成（结构对齐 /panel/api/packages 的渲染输入）。
func (p *Panel) xhxPackages(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil || p.cfg.XHXUpstream == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	type pkg struct {
		PackageCode string `json:"package_code"`
		Name        string `json:"name"`
		Remain      int64  `json:"remain"`
		Size        int64  `json:"size"`
		Used        int64  `json:"used"`
		EndTime     string `json:"end_time,omitempty"`
	}
	type row struct {
		UID      string `json:"uid"`
		Nickname string `json:"nickname"`
		Realm    string `json:"realm"`
		Remain   int64  `json:"remain"`
		Size     int64  `json:"size"`
		Packages []pkg  `json:"packages"`
		Error    string `json:"error,omitempty"`
	}
	out := make([]row, 0)
	for _, st := range p.cfg.XHXPool.List() {
		it := row{UID: st.UID, Nickname: st.Nickname, Realm: "xhx"}
		a := p.cfg.XHXPool.AuthByUID(st.UID)
		if a == nil {
			it.Error = "account not loaded"
			out = append(out, it)
			continue
		}
		packs, remain, size, err := p.cfg.XHXUpstream.CreditPackages(a)
		if err != nil {
			it.Error = err.Error()
			out = append(out, it)
			continue
		}
		for _, c := range packs {
			end := ""
			if c.Expire > 0 {
				end = time.Unix(c.Expire, 0).Format("2006-01-02")
			}
			used := c.Size - c.Remain
			if used < 0 {
				used = 0
			}
			it.Packages = append(it.Packages, pkg{PackageCode: c.Group, Name: c.Name, Remain: c.Remain, Size: c.Size, Used: used, EndTime: end})
		}
		it.Remain, it.Size = remain, size
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

func (p *Panel) xhxAccountPause(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	if !p.cfg.XHXPool.Pause(r.PathValue("uid")) {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (p *Panel) xhxAccountResume(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	if !p.cfg.XHXPool.Resume(r.PathValue("uid")) {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (p *Panel) xhxAccountKeepalive(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXUpstream == nil || p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	uid := r.PathValue("uid")
	a := p.cfg.XHXPool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	if err := p.cfg.XHXUpstream.RefreshToken(a); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := a.SaveAtomic(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_at": a.ExpiresAtValue()})
}

func (p *Panel) xhxLoginURL(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXUpstream == nil { writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用"); return }
	writeJSON(w, http.StatusOK, map[string]any{"url": p.cfg.XHXUpstream.AuthorizeURL("办公小浣熊客户端")})
}
