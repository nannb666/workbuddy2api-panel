package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

type stickyAction int

const (
	stickyActionPreserve stickyAction = iota
	stickyActionWait
	stickyActionRebind
	stickyActionNever
)

func stickyRebindOn(live livecfg.Snapshot) string {
	mode := strings.ToLower(strings.TrimSpace(live.StickyRebindOn))
	switch mode {
	case "quota", "never":
		return mode
	default:
		return "any"
	}
}

func allModelsRateLimited(st pool.Status, models []string) bool {
	if len(models) == 0 || len(st.RateLimitedModels) == 0 {
		return false
	}
	limited := make(map[string]bool, len(st.RateLimitedModels))
	for _, m := range st.RateLimitedModels {
		limited[m.Model] = true
	}
	for _, model := range models {
		if !limited[model] {
			return false
		}
	}
	return true
}

// stickyUnavailableAction 在绑定账号对同族候选全部不可用时，按 rebind_on 决定动作。
func (h *Handler) stickyUnavailableAction(uid string, models []string, realm string, crossRealm bool, live livecfg.Snapshot) stickyAction {
	mode := stickyRebindOn(live)
	if mode == "never" {
		return stickyActionNever
	}
	st, ok := h.cfg.Pool.Status(uid)
	if !ok {
		return stickyActionRebind
	}
	if st.Disabled || st.Paused || st.NoCredit {
		return stickyActionRebind
	}
	if floor := h.cfg.Pool.CreditFloor(); floor > 0 && st.CreditsEstimated < float64(floor) {
		return stickyActionRebind
	}
	if !crossRealm && realm != "" && st.Realm != realm {
		return stickyActionRebind
	}
	if st.ConcurrencyLimit > 0 && st.Concurrency >= st.ConcurrencyLimit {
		return stickyActionWait
	}
	if allModelsRateLimited(st, models) {
		if mode == "quota" {
			return stickyActionPreserve
		}
		return stickyActionRebind
	}
	if st.Cooling {
		reason := strings.ToLower(st.Reason)
		if st.CoolKind == "breaker" || strings.Contains(reason, "waf") || strings.Contains(reason, "11140") ||
			strings.Contains(reason, "content") || strings.Contains(reason, "server") {
			return stickyActionPreserve
		}
		if st.CoolKind == "hard_credit" {
			return stickyActionRebind
		}
		if mode == "quota" {
			return stickyActionPreserve
		}
		return stickyActionRebind
	}
	return stickyActionPreserve
}

// stickyFailurePreserve 根据失败分类决定是否保留绑定（true=保留，false=解绑重绑）。
func stickyFailurePreserve(err error, live livecfg.Snapshot) bool {
	mode := stickyRebindOn(live)
	if mode == "never" {
		return true
	}
	var ue *upstream.Error
	if errors.As(err, &ue) {
		switch ue.Kind {
		case upstream.ErrHardCredit, upstream.ErrUnauthorized, upstream.ErrSessionDead:
			return false
		case upstream.ErrSoftRate, upstream.ErrModelBlocked:
			return mode == "quota"
		default:
			return true
		}
	}
	// 传输层/连接/请求级错误不证明账号不可用，保留绑定。
	return true
}

// waitForStickyAccount 粘性账号并发满时按账号有界等待；返回命中的候选步骤下标。
// 队列满、超时、账号变为不可用或客户端取消时返回 false，由调用方借用其他号且不改绑。
func (h *Handler) waitForStickyAccount(ctx context.Context, uid string, chain []modelFamilyStep, bareModel, realm string, crossRealm bool, live livecfg.Snapshot) (int, bool) {
	if h == nil || h.cfg.Pool == nil || uid == "" {
		return -1, false
	}
	timeout := live.StickyWaitTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	maxWaiting := live.StickyMaxWaiting
	if maxWaiting <= 0 {
		maxWaiting = 3
	}

	h.stickyWaitMu.Lock()
	if h.stickyWaiters == nil {
		h.stickyWaiters = map[string]int{}
	}
	if h.stickyWaiters[uid] >= maxWaiting {
		h.stickyWaitMu.Unlock()
		return -1, false
	}
	h.stickyWaiters[uid]++
	h.stickyWaitMu.Unlock()
	defer func() {
		h.stickyWaitMu.Lock()
		if h.stickyWaiters[uid] <= 1 {
			delete(h.stickyWaiters, uid)
		} else {
			h.stickyWaiters[uid]--
		}
		h.stickyWaitMu.Unlock()
	}()

	models := []string{bareModel}
	if len(chain) > 0 {
		models = models[:0]
		for _, step := range chain {
			models = append(models, step.model)
		}
	}
	deadline := time.Now().Add(timeout)
	backoff := 100 * time.Millisecond
	for {
		if len(chain) > 0 {
			for i, step := range chain {
				if acct := h.cfg.Pool.PickByUIDForModel(uid, step.model); acct != nil {
					realmAllowed := len(step.realms) == 0
					for _, r := range step.realms {
						if r == acct.Realm() {
							realmAllowed = true
							break
						}
					}
					if realmAllowed {
						return i, true
					}
				}
			}
		} else if h.cfg.Pool.PickByUIDForModel(uid, bareModel) != nil {
			return 0, true
		}

		if st, ok := h.cfg.Pool.Status(uid); !ok || st.Disabled || st.Paused || st.NoCredit || st.Cooling || allModelsRateLimited(st, models) ||
			(h.cfg.Pool.CreditFloor() > 0 && st.CreditsEstimated < float64(h.cfg.Pool.CreditFloor())) {
			return -1, false
		}
		if ctx.Err() != nil {
			return -1, false
		}
		if !time.Now().Before(deadline) {
			return -1, false
		}
		sleep := backoff
		if rem := time.Until(deadline); rem < sleep {
			sleep = rem
		}
		select {
		case <-ctx.Done():
			return -1, false
		case <-time.After(sleep):
		}
		backoff = time.Duration(float64(backoff) * 1.5)
		if backoff > time.Second {
			backoff = time.Second
		}
	}
}
