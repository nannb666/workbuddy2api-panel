// balancejob.go 面板「刷新全部余额」的后台进度：逐号回调 → done/total 与明细，
// 前端按「全部签到」同款进度条轮询展示；与其他批量按钮一样按账号顺序排队执行。
package panel

import (
	"net/http"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/scheduler"
)

// BalanceItem 单号余额刷新结果（HTTP 响应与前端共用）。
type BalanceItem struct {
	UID      string `json:"uid"`
	Nickname string `json:"nickname"`
	Status   string `json:"status"` // ok | skip | error
	Message  string `json:"message"`
}

// balanceState 「刷新全部余额」后台任务状态。
type balanceState struct {
	mu      sync.Mutex
	running bool
	total   int
	done    int
	items   []BalanceItem
	started time.Time
}

// balanceState_ 惰性初始化「刷新全部余额」状态。
func (p *Panel) balanceState() *balanceState {
	p.balOnce.Do(func() { p.bal = &balanceState{} })
	return p.bal
}

// balanceAll POST /panel/api/balance_all：后台串行刷全量余额并记录进度。
func (p *Panel) balanceAll(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Scheduler == nil {
		writeErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	bs := p.balanceState()
	bs.mu.Lock()
	if bs.running {
		bs.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "刷新全部余额正在执行中"})
		return
	}
	total := len(p.cfg.Pool.List())
	bs.running, bs.total, bs.done, bs.items, bs.started = true, total, 0, nil, time.Now()
	bs.mu.Unlock()

	go func() {
		p.cfg.Scheduler.RunBalanceRefreshNowProgress(func(pr scheduler.BalanceProgress) {
			bs.mu.Lock()
			bs.items = append(bs.items, BalanceItem{
				UID: pr.UID, Nickname: pr.Nickname, Status: pr.Status, Message: pr.Message,
			})
			bs.done++
			if bs.done >= bs.total {
				bs.running = false
			}
			bs.mu.Unlock()
		})
		bs.mu.Lock()
		bs.running = false
		bs.mu.Unlock()
	}()
	logf("panel: 手动刷新全部余额已触发（共 %d 个号）", total)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true, "total": total})
}

// balanceAllStatus GET /panel/api/balance_all/status
func (p *Panel) balanceAllStatus(w http.ResponseWriter, r *http.Request) {
	bs := p.balanceState()
	bs.mu.Lock()
	out := map[string]any{
		"running": bs.running, "total": bs.total, "done": bs.done,
		"items": append([]BalanceItem(nil), bs.items...),
	}
	bs.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
