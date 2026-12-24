// keepalivejob.go 面板「全部保活」的后台进度：逐号回调 → done/total 与明细，
// 前端按「全部签到」同款进度条轮询展示。
package panel

import (
	"net/http"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/scheduler"
)

// KeepaliveItem 单号保活结果（HTTP 响应与前端共用）。
type KeepaliveItem struct {
	UID      string `json:"uid"`
	Nickname string `json:"nickname"`
	Status   string `json:"status"` // ok | skip | error
	Message  string `json:"message"`
}

// keepaliveState 「全部保活」后台任务状态。
type keepaliveState struct {
	mu      sync.Mutex
	running bool
	total   int
	done    int
	items   []KeepaliveItem
	started time.Time
}

// keepaliveState_ 惰性初始化「全部保活」状态。
func (p *Panel) keepaliveState() *keepaliveState {
	p.kaOnce.Do(func() { p.ka = &keepaliveState{} })
	return p.ka
}

// keepaliveAll POST /panel/api/keepalive_all：后台串行跑全量 token 保活并记录进度。
func (p *Panel) keepaliveAll(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Scheduler == nil {
		writeErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	ks := p.keepaliveState()
	ks.mu.Lock()
	if ks.running {
		ks.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "全部保活正在执行中"})
		return
	}
	total := len(p.cfg.Pool.List())
	ks.running, ks.total, ks.done, ks.items, ks.started = true, total, 0, nil, time.Now()
	ks.mu.Unlock()

	go func() {
		p.cfg.Scheduler.RunKeepaliveNowProgress(func(pr scheduler.KeepaliveProgress) {
			ks.mu.Lock()
			ks.items = append(ks.items, KeepaliveItem{
				UID: pr.UID, Nickname: pr.Nickname, Status: pr.Status, Message: pr.Message,
			})
			ks.done++
			if ks.done >= ks.total {
				ks.running = false
			}
			ks.mu.Unlock()
		})
		ks.mu.Lock()
		ks.running = false
		ks.mu.Unlock()
	}()
	logf("panel: 手动全量保活已触发（共 %d 个号）", total)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true, "total": total})
}

// keepaliveAllStatus GET /panel/api/keepalive_all/status
func (p *Panel) keepaliveAllStatus(w http.ResponseWriter, r *http.Request) {
	ks := p.keepaliveState()
	ks.mu.Lock()
	out := map[string]any{
		"running": ks.running, "total": ks.total, "done": ks.done,
		"items": append([]KeepaliveItem(nil), ks.items...),
	}
	ks.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
