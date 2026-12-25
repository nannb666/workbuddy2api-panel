// sessions.go 账号「设备管理」接口：查该账号在 WorkBuddy 官方的登录设备列表 /
// 踢指定设备 / 一键踢掉除 current_device_id 以外的所有设备。
package panel

import (
	"encoding/json"
	"io"
	"net/http"
)

// accountSessions GET /panel/api/accounts/{uid}/sessions
func (p *Panel) accountSessions(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	snap, err := p.cfg.Upstream.ListAuthSessions(a)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "sessions: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "current_device_id": snap.CurrentDeviceID,
		"known_devices": snap.KnownDevices, "unknown_device_count": snap.UnknownDeviceCount,
	})
}

// accountSessionRevoke POST /panel/api/accounts/{uid}/sessions/revoke  {"device_id":"..."}
func (p *Panel) accountSessionRevoke(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	var in struct {
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil || in.DeviceID == "" {
		writeErr(w, http.StatusBadRequest, "device_id required")
		return
	}
	res, err := p.cfg.Upstream.RevokeAuthDevice(a, in.DeviceID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "revoke: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "device_id": in.DeviceID,
		"revoked_session_ids": res.RevokedSessionIDs, "unprocessed_session_ids": res.UnprocessedSessionIDs,
	})
}

// accountSessionRevokeOthers POST /panel/api/accounts/{uid}/sessions/revoke_others
// 一键踢掉除当前设备（current_device_id）以外的所有已知设备。
func (p *Panel) accountSessionRevokeOthers(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	snap, err := p.cfg.Upstream.ListAuthSessions(a)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "sessions: "+err.Error())
		return
	}
	revokedDevices, revokedSessions := 0, 0
	var failed []string
	for _, d := range snap.KnownDevices {
		if d.DeviceID == snap.CurrentDeviceID {
			continue
		}
		res, err := p.cfg.Upstream.RevokeAuthDevice(a, d.DeviceID)
		if err != nil {
			failed = append(failed, d.DeviceName+"("+d.DeviceID+"): "+err.Error())
			continue
		}
		revokedDevices++
		revokedSessions += len(res.RevokedSessionIDs)
		if len(res.UnprocessedSessionIDs) > 0 {
			failed = append(failed, d.DeviceName+"("+d.DeviceID+"): 部分会话未处理")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "revoked_devices": revokedDevices,
		"revoked_sessions": revokedSessions, "failed": failed,
	})
}
