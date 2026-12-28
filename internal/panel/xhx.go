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
	xhxscheduler "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/scheduler"
	xhxserver "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/server"
	xhxupstream "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/upstream"
)

// SetXHXRuntime 注入小浣熊运行态并注册其面板路由（在 Panel.New 之后、服务启动之前调用）。
func (p *Panel) SetXHXRuntime(pool *xhxpool.Pool, up *xhxupstream.Client, sch *xhxscheduler.Scheduler, h *xhxserver.Handler, authDir string) {
	p.cfg.XHXPool, p.cfg.XHXUpstream, p.cfg.XHXScheduler, p.cfg.XHXHandler, p.cfg.XHXAuthDir = pool, up, sch, h, authDir
	p.mux.HandleFunc("GET /panel/api/xhx/overview", p.withAuth(p.xhxOverview))
	p.mux.HandleFunc("GET /panel/api/xhx/models", p.withAuth(p.xhxModels))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/import", p.withAuth(p.xhxAccountImport))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/checkin", p.withAuth(p.xhxAccountCheckin))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/bind_device", p.withAuth(p.xhxAccountBindDevice))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/balance", p.withAuth(p.xhxAccountBalance))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/disable", p.withAuth(p.xhxAccountDisable))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/enable", p.withAuth(p.xhxAccountEnable))
	p.mux.HandleFunc("POST /panel/api/xhx/accounts/{uid}/remove", p.withAuth(p.xhxAccountRemove))
}

func (p *Panel) xhxOverview(w http.ResponseWriter, r *http.Request) {
	if p.cfg.XHXPool == nil {
		writeErr(w, http.StatusNotImplemented, "小浣熊 provider 未启用")
		return
	}
	list := p.cfg.XHXPool.List()
	total, healthy, cooling, disabled, inFlight := len(list), 0, 0, 0, 0
	for _, st := range list {
		if st.Disabled {
			disabled++
		} else if st.Cooling {
			cooling++
		} else {
			healthy++
		}
		inFlight += st.InFlight
	}
	lim := p.cfg.XHXPool.Limits()
	writeJSON(w, http.StatusOK, map[string]any{
		"version": p.cfg.Version, "total": total, "healthy": healthy, "cooling": cooling,
		"disabled": disabled, "paused": 0, "in_flight": inFlight, "concurrency_limit": lim.MaxInFlight,
		"accounts": list,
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
