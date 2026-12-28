// device_token.go 面板侧 X-Device-Token 推送/状态接口（鉴权同其它 /panel/api）。
package panel

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

func deviceTokenStatusMap(st upstream.DeviceTokenStatus) map[string]any {
	m := map[string]any{
		"ok": true, "mode": st.Mode, "ready": st.Ready, "stale": st.Stale,
		"token_prefix": st.TokenPrefix, "token_len": st.TokenLen,
	}
	if st.Source != "" {
		m["source"] = st.Source
	}
	if st.UpdatedAt != "" {
		m["updated_at"] = st.UpdatedAt
	}
	if st.ExpiresAt != "" {
		m["expires_at"] = st.ExpiresAt
	}
	if st.Auto != nil {
		m["auto"] = st.Auto
	}
	return m
}

func (p *Panel) deviceTokenStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.DeviceTokenStatus()))
}

type deviceTokenInput struct {
	Token      string `json:"token"`
	TTLSeconds int64  `json:"ttl_seconds"`
}

func readDeviceTokenInput(w http.ResponseWriter, r *http.Request) (deviceTokenInput, bool) {
	var in deviceTokenInput
	if err := json.NewDecoder(io.LimitReader(r.Body, 128<<10)).Decode(&in); err != nil || in.Token == "" {
		writeErr(w, http.StatusBadRequest, "invalid device token body")
		return in, false
	}
	if in.TTLSeconds < 0 || in.TTLSeconds > 86400 {
		writeErr(w, http.StatusBadRequest, "ttl_seconds must be 0..86400")
		return in, false
	}
	return in, true
}

func (p *Panel) deviceTokenSet(w http.ResponseWriter, r *http.Request) {
	in, ok := readDeviceTokenInput(w, r)
	if !ok {
		return
	}
	if err := p.cfg.Upstream.SetDeviceToken(in.Token, time.Duration(in.TTLSeconds)*time.Second); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.DeviceTokenStatus()))
}

func (p *Panel) deviceTokenClear(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("all") == "1" {
		p.cfg.Upstream.ClearAllDeviceTokens()
	} else {
		p.cfg.Upstream.ClearDeviceToken()
	}
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.DeviceTokenStatus()))
}

func (p *Panel) deviceTokenRefresh(w http.ResponseWriter, r *http.Request) {
	p.cfg.Upstream.RefreshDeviceTokenCache()
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.DeviceTokenStatus()))
}

// deviceTokenRun 手动立即执行一次内置 SDK 供给器取 token（面板「立即获取」按钮）。
// SDK 调用是异步的，返回后前端轮询 device_token 状态看上次/下次时间变化。
func (p *Panel) deviceTokenRun(w http.ResponseWriter, r *http.Request) {
	if err := p.cfg.Upstream.TriggerDeviceTokenFeederNow(); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "triggered": true})
}

func (p *Panel) accountDeviceTokenStatus(w http.ResponseWriter, r *http.Request) {
	a := p.cfg.Pool.AuthByUID(r.PathValue("uid"))
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.AccountDeviceTokenStatus(a)))
}

func (p *Panel) accountDeviceTokenSet(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	in, ok := readDeviceTokenInput(w, r)
	if !ok {
		return
	}
	if err := p.cfg.Upstream.SetAccountDeviceToken(uid, in.Token, time.Duration(in.TTLSeconds)*time.Second); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.AccountDeviceTokenStatus(a)))
}

func (p *Panel) accountDeviceTokenClear(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	p.cfg.Upstream.ClearAccountDeviceToken(uid)
	writeJSON(w, http.StatusOK, deviceTokenStatusMap(p.cfg.Upstream.AccountDeviceTokenStatus(a)))
}

func (p *Panel) accountSessionStatus(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res, err := p.cfg.Upstream.CheckSessionStatus(ctx, a)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	info := poolSessionStatus(res)
	p.cfg.Pool.RecordSessionStatus(uid, info)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "revoked": info.Revoked, "reason": info.Reason, "title": info.Title,
		"content": info.Content, "revoked_at": info.RevokedAt, "checked_at": info.CheckedAt,
		"http_status": info.HTTPStatus,
	})
}

func poolSessionStatus(res upstream.SessionStatusResult) pool.SessionStatusInfo {
	return pool.SessionStatusInfo{
		Revoked: res.Revoked, Reason: res.Reason, Title: res.Title, Content: res.Content,
		RevokedAt: res.RevokedAt, CheckedAt: time.Now().UTC(), HTTPStatus: res.HTTPStatus,
	}
}
