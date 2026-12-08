// checkinjob.go 面板「全部签到」的后台进度：逐号回调 → done/total 与明细，
// 前端按 importBox 同款进度条轮询展示。
package panel

import (
	"net/http"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/scheduler"
)

// CheckinItem 单号签到结果（HTTP 响应与前端共用）。
type CheckinItem struct {
	UID      string `json:"uid"`
	Nickname string `json:"nickname"`
	Status   string `json:"status"` // ok | skip | error
	Message  string `json:"message"`
}

// checkinState 「全部签到」后台任务状态。
type checkinState struct {
	mu      sync.Mutex
	running bool
	total   int
	done    int
	items   []CheckinItem
	started time.Time
}

// checkinState_ 惰性初始化「全部签到」状态。
func (p *Panel) checkinState() *checkinState {
	p.ckOnce.Do(func() { p.ck = &checkinState{} })
	return p.ck
}

// checkinAll POST /panel/api/checkin_all：后台串行跑全量签到并记录进度。
func (p *Panel) checkinAll(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Scheduler == nil {
		writeErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	cs := p.checkinState()
	cs.mu.Lock()
	if cs.running {
		cs.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "全部签到正在执行中"})
		return
	}
	total := len(p.cfg.Pool.List())
	cs.running, cs.total, cs.done, cs.items, cs.started = true, total, 0, nil, time.Now()
	cs.mu.Unlock()

	go func() {
		p.cfg.Scheduler.RunCheckinNowProgress(func(pr scheduler.CheckinProgress) {
			cs.mu.Lock()
			cs.items = append(cs.items, CheckinItem{
				UID: pr.UID, Nickname: pr.Nickname, Status: pr.Status, Message: pr.Message,
			})
			cs.done++
			// 最后一个号的回调已到即视为完成：scheduler 回调之后还要跑
			// RunStreakBonusNow（连登自检），那段时间不该让前端一直显示「执行中」。
			if cs.done >= cs.total {
				cs.running = false
			}
			cs.mu.Unlock()
		})
		cs.mu.Lock()
		cs.running = false
		cs.mu.Unlock()
	}()
	logf("panel: 手动全量签到已触发（含猫猫旅行，共 %d 个号）", total)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "started": true, "total": total})
}

// checkinAllStatus GET /panel/api/checkin_all/status
func (p *Panel) checkinAllStatus(w http.ResponseWriter, r *http.Request) {
	cs := p.checkinState()
	cs.mu.Lock()
	out := map[string]any{
		"running": cs.running, "total": cs.total, "done": cs.done,
		"items": append([]CheckinItem(nil), cs.items...),
	}
	cs.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
