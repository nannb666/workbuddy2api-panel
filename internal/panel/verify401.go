// verify401.go 面板侧 401 统一求证：与 server/handler 的 ErrUnauthorized 相同口径，
// 所有收到上游 401 的入口先 VerifySessionByRefresh 再决定是否惩罚。
package panel

import (
	"log"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// verify401 返回 verdict：
//   - VerifyAlive: 已刷新并 SaveAtomic，调用方应重试原请求；
//   - VerifyInconclusive: 已做短冷却，不应判死；
//   - VerifyDead: 已禁用（需重登）。
func (p *Panel) verify401(a *auth.Auth) upstream.VerifyVerdict {
	v := p.cfg.Upstream.VerifySessionByRefresh(a)
	switch v {
	case upstream.VerifyAlive:
		if err := a.SaveAtomic(); err != nil {
			log.Printf("401 verify refresh save uid=%s: %v", a.UID, err)
		}
	case upstream.VerifyInconclusive:
		cd := 600 * time.Second
		if p.cfg.Live != nil {
			if d := p.cfg.Live.Load().SoftCooldown; d > 0 {
				cd = d
			}
		}
		p.cfg.Pool.CooldownSoftRate(a.UID, cd, time.Time{}, "401 unauthorized (inconclusive)")
	default:
		p.cfg.Pool.Disable(a.UID, "401 unauthorized (re-login required)")
	}
	return v
}
