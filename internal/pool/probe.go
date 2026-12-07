package pool

import "time"

// DisabledReason 返回账号是否被禁用及禁用原因（零值账号 → false, ""）。
// 面板探活据此区分「自动禁用（401/12153，可被探活恢复）」与「人工禁用」。
func (p *Pool) DisabledReason(uid string) (bool, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.byUID[uid]
	if !ok || !e.disabled {
		return false, ""
	}
	return true, e.reason
}

// ClearPenalties 清除账号的冷却 / 熔断 / 模型级冷却 / 连败计数，但**不动**
// disabled 与 paused。供探活成功时使用：账号只是临时冷却时直接恢复选号；
// 人工禁用与暂停选号不因探活被意外打开（需要显式解冻/恢复选号）。
func (p *Pool) ClearPenalties(uid string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.byUID[uid]
	if !ok {
		return false
	}
	e.until = time.Time{}
	e.coolKind = 0
	e.reason = ""
	e.softStreak = 0
	e.modelCooldowns = nil
	e.sessionDeadFails = 0
	e.fails = 0
	e.retryCount = 0
	e.breakerUntil = time.Time{}
	e.degradeUntil = time.Time{}
	p.dirty.Store(true)
	return true
}

// UnlockModelLocks 清除所有账号上指定模型的模型级冷却（6004/11102/11158），
// 返回被清理的账号数。面板「模型锁池」的手动解除封锁按钮使用。
func (p *Pool) UnlockModelLocks(model string) int {
	if model == "" {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.byUID {
		if len(e.modelCooldowns) == 0 {
			continue
		}
		if _, ok := e.modelCooldowns[model]; ok {
			delete(e.modelCooldowns, model)
			n++
		}
		if len(e.modelCooldowns) == 0 {
			e.modelCooldowns = nil
		}
	}
	if n > 0 {
		p.dirty.Store(true)
	}
	return n
}
