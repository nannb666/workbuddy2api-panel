package panel

import "net/http"

// tasksSweep 手动触发一轮任务补领清扫（原 schedule.task_sweep 定时任务改成任务中心按钮）。
func (p *Panel) tasksSweep(w http.ResponseWriter, r *http.Request) {
	stats := p.RunTaskSweepOnce()
	writeJSON(w, http.StatusOK, stats)
}

// tasksBlackcat 手动触发夜猫子对话补足（原 schedule.blackcat 定时任务改成任务中心按钮）。
// 仅 23:00–08:00 计数窗口内有效，窗口外 RunBlackcatNow 会记日志并跳过。
func (p *Panel) tasksBlackcat(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Scheduler == nil {
		writeErr(w, http.StatusNotImplemented, "scheduler not available")
		return
	}
	go p.cfg.Scheduler.RunBlackcatNow()
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "queued": true})
}
