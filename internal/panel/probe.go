// probe.go 账号探活：用 billing 余额接口判断 token 是否还活着，并据此恢复/禁用账号。
//
// 语义（与面板「探活」「全部探活」以及登录/导入后的自动探活共用）：
//   - 探活 200：清冷却/熔断/模型级冷却；若账号是被 401/12153 自动禁用 → 解禁；
//     人工禁用的保持禁用（reason 不含上述标记）。
//   - 探活 401：直接禁用，reason 标 401，需人工重登后才能再探活恢复。
//   - 其他错误：只报告，不改状态（网络抖动不代表账号坏了）。
//
// 探活用 billing UserResource：不消耗对话额度，且 401 与正常能明确区分。
package panel

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// ProbeResult 单号探活结果（HTTP 响应与前端共用）。
type ProbeResult struct {
	UID       string `json:"uid"`
	Nickname  string `json:"nickname"`
	Status    string `json:"status"` // ok | 401 | error
	Message   string `json:"message"`
	Disabled  bool   `json:"disabled"`  // 探活后仍禁用（人工禁用）
	Recovered bool   `json:"recovered"` // 本次探活解除了自动禁用/冷却
}

// probeState 「全部探活」后台任务状态。
type probeState struct {
	mu      sync.Mutex
	running bool
	total   int
	done    int
	items   []ProbeResult
	started time.Time
}

// probeAutoReason 判断禁用原因是否属于「自动禁用、可被探活恢复」。
// 人工禁用（manual disable）、11140 风控等保持原状。
func probeAutoReason(reason string) bool {
	r := strings.ToLower(reason)
	return strings.Contains(r, "401") || strings.Contains(r, "12153") || strings.Contains(r, "session dead")
}

// errStatus 取 *upstream.Error 的 HTTP 状态码；非上游错误返回 0。
func errStatus(err error) int {
	var ue *upstream.Error
	if errors.As(err, &ue) {
		return ue.Status
	}
	return 0
}

// probeOne 单号探活并落状态。
func (p *Panel) probeOne(uid string) ProbeResult {
	res := ProbeResult{UID: uid}
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		res.Status, res.Message = "error", "账号不存在"
		return res
	}
	res.Nickname = a.Nickname
	// 与「余额」按钮同接口：探活顺便把积分/到期桶写回池内，避免再点一次余额。
	remain, total, expiring, earliestAt, earliestRemaining, buckets, err :=
		p.cfg.Upstream.UserResourceSnapshot(a, p.expiringSoonWindow())
	if err != nil {
		if errStatus(err) == http.StatusUnauthorized {
			v := p.verify401(a)
			if v == upstream.VerifyAlive {
				remain, total, expiring, earliestAt, earliestRemaining, buckets, err =
					p.cfg.Upstream.UserResourceSnapshot(a, p.expiringSoonWindow())
				if err == nil {
					goto gotSnapshot
				}
			} else if v == upstream.VerifyDead {
				res.Status, res.Message, res.Disabled = "401", "401 unauthorized，refresh 被拒，已禁用（需重登）", true
				return res
			} else {
				res.Status, res.Message = "error", "401 unauthorized（refresh 无判词，已短冷却）"
				return res
			}
		}
		res.Status = "error"
		res.Message = "探活失败：" + err.Error()
		return res
	}
gotSnapshot:
	p.cfg.Pool.SetCreditsSnapshot(uid, pool.CreditsSnapshot{
		Remain:            remain,
		Total:             total,
		Expiring:          expiring,
		EarliestAt:        earliestAt,
		EarliestRemaining: earliestRemaining,
		ExpiryBuckets:     poolExpiryBuckets(buckets),
	})
	// 11140 账号级风控限制探针：用无效模型名发最小 chat 请求（不生成、不扣积分），
	// 上游先做账号风控校验、后做模型校验——受限账号回 403/11140，健康账号回 400/11102。
	// 命中即按账号限制禁用（与 chat 主链路 11140 处置同口径），不走「探活通过」。
	if restricted, _, rbody, rerr := p.cfg.Upstream.ProbeAccountRestriction(a); rerr == nil && restricted {
		reason := "account restricted by upstream (11140 request illegal); appeal in WorkBuddy (submit feedback) to lift the restriction"
		if !upstream.IsAccountRestricted(rbody) {
			reason = "account restricted by upstream (11140 unusual activity); appeal in WorkBuddy (submit feedback) to lift the restriction"
		}
		p.cfg.Pool.Disable(uid, reason)
		res.Status, res.Message, res.Disabled = "11140", "账号被上游 11140 风控限制（request illegal / unusual activity）", true
		return res
	} else if rerr != nil {
		log.Printf("panel: probe restriction uid=%s err=%v", uid, rerr)
	}
	disabled, reason := p.cfg.Pool.DisabledReason(uid)
	switch {
	case disabled && probeAutoReason(reason):
		p.cfg.Pool.Revive(uid)
		res.Status, res.Message, res.Recovered = "ok", "探活通过，已解除自动禁用", true
	case disabled:
		res.Status, res.Message, res.Disabled = "ok", "探活通过（人工禁用，未自动解禁）", true
	default:
		p.cfg.Pool.ClearPenalties(uid)
		res.Status, res.Message, res.Recovered = "ok", "探活通过", true
	}
	return res
}

// autoProbe 登录/导入成功后异步探活：新 token 若是好的，顺手把 401 自动禁用解掉，
// 不需要用户再手点一次「探活」。
func (p *Panel) autoProbe(uid string) {
	go func() {
		res := p.probeOne(uid)
		if res.Recovered || res.Status != "ok" {
			logf("panel: 自动探活 uid=%s status=%s %s", uid, res.Status, res.Message)
		}
	}()
}

// logf 轻量日志包装（保持调用点简短）。
func logf(format string, args ...any) { log.Printf(format, args...) }

// probeState_ 惰性初始化「全部探活」状态。
func (p *Panel) probeState() *probeState {
	p.probeOnce.Do(func() { p.ps = &probeState{} })
	return p.ps
}

// accountProbe POST /panel/api/accounts/{uid}/probe
func (p *Panel) accountProbe(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	res := p.probeOne(uid)
	writeJSON(w, http.StatusOK, map[string]any{"ok": res.Status == "ok", "result": res})
}

// probeAllStart POST /panel/api/accounts/probe_all body {"uids":[...]}
// uids 为空时按池内顺序跑（前端传当前表格顺序：排序 + 筛选后的顺序）。
func (p *Panel) probeAllStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UIDs []string `json:"uids"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body)
	// 去重（前端历史版本/手工调用可能传重复 uid），保持传入顺序。
	uids := make([]string, 0, len(body.UIDs))
	seen := make(map[string]bool, len(body.UIDs))
	for _, uid := range body.UIDs {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		uids = append(uids, uid)
	}
	if len(uids) == 0 {
		for _, st := range p.cfg.Pool.List() {
			uids = append(uids, st.UID)
		}
	}
	ps := p.probeState()
	ps.mu.Lock()
	if ps.running {
		ps.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "message": "全部探活正在执行中"})
		return
	}
	ps.running, ps.total, ps.done, ps.items, ps.started = true, len(uids), 0, nil, time.Now()
	ps.mu.Unlock()

	go func(list []string) {
		for _, uid := range list {
			res := p.probeOne(uid)
			ps.mu.Lock()
			ps.items = append(ps.items, res)
			ps.done++
			ps.mu.Unlock()
		}
		ps.mu.Lock()
		ps.running = false
		ps.mu.Unlock()
	}(uids)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "total": len(uids)})
}

// probeAllStatus GET /panel/api/accounts/probe_all/status
func (p *Panel) probeAllStatus(w http.ResponseWriter, r *http.Request) {
	ps := p.probeState()
	ps.mu.Lock()
	out := map[string]any{
		"running": ps.running, "total": ps.total, "done": ps.done,
		"items": append([]ProbeResult(nil), ps.items...),
	}
	ps.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

// modelUnlock POST /panel/api/model_locks/unlock body {"model":"..."}
// 手动解除模型锁：清掉该模型在所有账号上的模型级冷却，下一次请求就会重试。
func (p *Panel) modelUnlock(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil || strings.TrimSpace(body.Model) == "" {
		writeErr(w, http.StatusBadRequest, "model required")
		return
	}
	n := p.cfg.Pool.UnlockModelLocks(strings.TrimSpace(body.Model))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cleared": n})
}
