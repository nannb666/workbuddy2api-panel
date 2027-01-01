package server

import (
	"sort"
	"strconv"
	"strings"
)

// 同系列模型自动回退：把同一个基座模型的免费/付费/区域/高速变体归为一族。
//
// 判定以官方 /v3/config productFeaturesConfig.ModelRateLimitCap.lines 的
// freeId → paidId 为准（allowPaidSwitch=true 的条目）；没有官方映射时，再按
// 模型 ID 去掉 -paid / -free / -sg / -highspeed 后缀做同族判定。不做「按最后
// 一个 - 切前缀」这种会误伤 GPT/GLM 等真实型号的猜测。
var modelFamilyVariantSuffixes = []string{"paid", "free", "sg", "highspeed"}

// modelFamilyKey 返回模型 ID 的同族键；没有已知变体后缀时就是小写模型 ID 本身。
func modelFamilyKey(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	for {
		i := strings.LastIndexByte(s, '-')
		if i <= 0 {
			return s
		}
		suffix := s[i+1:]
		matched := false
		for _, v := range modelFamilyVariantSuffixes {
			if suffix == v {
				matched = true
				break
			}
		}
		if !matched {
			return s
		}
		s = s[:i]
	}
}

type modelFamilyCandidate struct {
	id           string
	hasRate      bool
	rate         float64
	sameRealm    bool
	realms       map[string]bool // 该候选实际存在且未被隐藏的域（只记本次允许的域）
	isRequested  bool
	hasAvailable bool
	bestPriority int // 能服务该候选的最高账号优先级（账号优先级是项目选号最高键）
}

// modelFamilyStep 同系列回退链的一步：模型名 + 该模型实际存在的域。
// 仅存在于单一域的候选（如 CN-only 的 deepseek-v4.1-flash-paid）必须锁域，
// 不能再让 PickExcludingForModelRealms 把 global 账号也拿去试 11102。
type modelFamilyStep struct {
	model  string
	realms []string
}

func sortedRealms(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for _, r := range []string{"cn", "global"} {
		if m[r] {
			out = append(out, r)
		}
	}
	return out
}

// modelFamilyFallbackChain 返回本次请求的同系列候选模型链（包含原模型）。
// 只在 pool.model_family_fallback=true 时启用；关闭 / 没有候选时返回 nil。
//
// 候选范围按现有跨域规则：显式 cn:/global: 前缀只在本域找；裸名开启
// cross_domain_fallback 时两域都可以找。排序把「账号优先级」放在前面：能服务该
// 候选的最高账号优先级高的优先；同优先级时原模型优先，再按生效倍率从低到高、
// 当前域优先。因此高优先级国际版号的 -flash 限流而 -sg 可用时，-sg 会排在
// 低优先级国内号的 -flash/-paid 之前。
func (h *Handler) modelFamilyFallbackChain(realm, requested string, crossRealm bool) []modelFamilyStep {
	live := h.loadLive()
	if !live.ModelFamilyFallback || requested == "" || h.cfg.Upstream == nil {
		return nil
	}
	allowed := map[string]bool{}
	if realm == "global" {
		allowed["global"] = true
	} else {
		allowed["cn"] = true
	}
	if crossRealm && h.cfg.GlobalEnabled {
		allowed["cn"] = true
		allowed["global"] = true
	}

	cands := make(map[string]*modelFamilyCandidate)
	add := func(r, id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, hidden := live.HiddenModels[r+":"+id]; hidden {
			return
		}
		rateStr := strings.TrimSpace(h.cfg.Upstream.ModelRate(r, id))
		rate, rateOK := 0.0, false
		if rateStr != "" {
			if v, err := strconv.ParseFloat(rateStr, 64); err == nil {
				rate, rateOK = v, true
			}
		}
		c := cands[id]
		if c == nil {
			c = &modelFamilyCandidate{id: id, realms: map[string]bool{}}
			cands[id] = c
		}
		c.realms[r] = true
		if rateOK && (!c.hasRate || rate < c.rate) {
			c.rate, c.hasRate = rate, true
		}
		if r == realm {
			c.sameRealm = true
		}
	}
	if allowed["cn"] {
		for _, mi := range h.fetchDynamicModels() {
			add("cn", mi.ID)
		}
	}
	if allowed["global"] {
		ids := h.globalModelIDsForFamilyFallback()
		for _, id := range ids {
			add("global", id)
		}
	}
	// 官方 ModelRateLimitCap 的 freeId → paidId 关系：即便付费目标未出现在当前
	// 目录（或目录刚刷新失败），也把它作为强候选补进来；是否真能服务仍由选号决定。
	capFamily := map[string]bool{}
	for r := range allowed {
		if paid := strings.TrimSpace(h.cfg.Upstream.ModelRateLimitPaid(r, requested)); paid != "" {
			capFamily[paid] = true
			add(r, paid)
		}
	}

	family := modelFamilyKey(requested)
	if cands[requested] == nil {
		cands[requested] = &modelFamilyCandidate{id: requested, realms: map[string]bool{}}
		for r := range allowed {
			cands[requested].realms[r] = true
		}
	}
	cands[requested].isRequested = true

	// 账号优先级是项目选号的最高排序键：每个候选先算「能服务它的最高账号优先级」。
	// 高优先级国际版账号能服务 -sg 时，-sg 候选就会排在需要低优先级国内号的
	// -flash/-paid 前面；同优先级再按原模型优先、生效倍率从低到高。
	if h.cfg.Pool != nil {
		for _, c := range cands {
			for r := range c.realms {
				for _, uid := range h.cfg.Pool.AvailableUIDsForModelRealms(c.id, r, false) {
					pr, ok := h.cfg.Pool.AccountPriority(uid)
					if !ok {
						pr = 0
					}
					if !c.hasAvailable || pr > c.bestPriority {
						c.hasAvailable = true
						c.bestPriority = pr
					}
				}
			}
		}
	}

	allCands := make([]*modelFamilyCandidate, 0, len(cands))
	for id, c := range cands {
		if id != requested && modelFamilyKey(id) != family && !capFamily[id] {
			continue
		}
		allCands = append(allCands, c)
	}
	sort.SliceStable(allCands, func(i, j int) bool {
		a, b := allCands[i], allCands[j]
		if a.hasAvailable != b.hasAvailable {
			return a.hasAvailable
		}
		if a.hasAvailable && a.bestPriority != b.bestPriority {
			return a.bestPriority > b.bestPriority
		}
		if a.isRequested != b.isRequested {
			return a.isRequested
		}
		if a.hasRate != b.hasRate {
			return a.hasRate
		}
		if a.hasRate && a.rate != b.rate {
			return a.rate < b.rate
		}
		if a.sameRealm != b.sameRealm {
			return a.sameRealm
		}
		return a.id < b.id
	})
	chain := make([]modelFamilyStep, 0, len(allCands))
	for _, c := range allCands {
		chain = append(chain, modelFamilyStep{model: c.id, realms: sortedRealms(c.realms)})
	}
	if len(chain) <= 1 {
		return nil
	}
	return chain
}

// globalModelIDsForFamilyFallback 只读 global 模型目录，不调用
// fetchGlobalModels（后者会 PickExcludingForRealm 选探测账号、推进 lastUsed/
// usedSeq，干扰真实选号）。缓存为空时用一个现成 global 账号的
// FetchGlobalModelInfos 触发一次目录探测（不再选号）。
func (h *Handler) globalModelIDsForFamilyFallback() []string {
	if names := h.cfg.Upstream.GlobalModelNamesCached(); len(names) > 0 {
		return names
	}
	if h.cfg.Pool == nil {
		return nil
	}
	for _, st := range h.cfg.Pool.List() {
		if st.Realm != "global" {
			continue
		}
		a := h.cfg.Pool.AuthByUID(st.UID)
		if a == nil {
			continue
		}
		infos := h.cfg.Upstream.FetchGlobalModelInfos(a)
		ids := make([]string, 0, len(infos))
		for _, mi := range infos {
			ids = append(ids, mi.ID)
		}
		if len(ids) > 0 {
			return ids
		}
	}
	return nil
}

// familyStepIndexForUID 返回同系列候选链中该账号此刻能服务的第一步下标。
// 找不到返回 -1。供「粘性优先于账号优先级」：粘性号的主模型被限流、但同族
// 其他模型可用时，把该号可用的那一步提到链首，不能让全局优先级抢走粘性。
func (h *Handler) familyStepIndexForUID(chain []modelFamilyStep, uid string) int {
	if uid == "" || h.cfg.Pool == nil {
		return -1
	}
	for i, step := range chain {
		for _, r := range step.realms {
			for _, u := range h.cfg.Pool.AvailableUIDsForModelRealms(step.model, r, false) {
				if u == uid {
					return i
				}
			}
		}
	}
	return -1
}

// hasHealthyForRequestModel 报告当前请求可用的模型容量（和选号路径同口径）：
// 有任一账号 healthyForModel 且未被积分保底/模型冷却拦住。
func (h *Handler) hasHealthyForRequestModel(realm, model string, crossRealm bool) bool {
	if h.cfg.Pool.HasHealthyForModelRealm(model, realm) {
		return true
	}
	if crossRealm && h.cfg.GlobalEnabled {
		return h.cfg.Pool.HasHealthyForModelRealm(model, otherRealm(realm))
	}
	return false
}
