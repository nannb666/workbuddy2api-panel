package pool

import (
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// 用户决策：选号顺序 = 粘性 > 账号优先级 > 选号优先 > 成本分层 > 首选域 > 权重；
// 选号优先为严格最优（只选最优账号，同值再按权重打散），且不被成本层覆盖。
func TestPreferRatioStrictlyBeatsCostTier(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "free-low", AccessToken: "a1"})
	p.Add(&auth.Auth{UID: "paid-high", AccessToken: "a2"})
	p.SetCredits("free-low", 50, 1000)   // 5%，模型实测免费 tier 0
	p.SetCredits("paid-high", 900, 1000) // 90%，模型实测收费 tier 2
	p.SetPrefer("ratio", -1)
	now := time.Now()
	p.mu.Lock()
	p.byUID["free-low"].modelCost = map[string]modelCostEntry{"m": {CostPer1k: 0, LastSeen: now}}
	p.byUID["paid-high"].modelCost = map[string]modelCostEntry{"m": {CostPer1k: 1.5, LastSeen: now}}
	p.mu.Unlock()

	for i := 0; i < 20; i++ {
		got := p.PickExcludingForModel(nil, "m")
		if got == nil || got.UID != "paid-high" {
			t.Fatalf("iter %d: prefer=ratio 应压过成本分层，got %+v", i, got)
		}
	}
}

// 账号优先级高于选号优先：高优先级低比例号压过低优先级高比例号。
func TestPriorityBeatsPrefer(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "prio-low-ratio", AccessToken: "a1"})
	p.Add(&auth.Auth{UID: "normal-high-ratio", AccessToken: "a2"})
	p.SetCredits("prio-low-ratio", 100, 1000)
	p.SetCredits("normal-high-ratio", 900, 1000)
	p.SetAccountPriority("prio-low-ratio", 5)
	p.SetPrefer("ratio", -1)
	for i := 0; i < 10; i++ {
		got := p.Pick()
		if got == nil || got.UID != "prio-low-ratio" {
			t.Fatalf("iter %d: 优先级应高于选号优先，got %+v", i, got)
		}
	}
}

// 新粘性会话分配也尊重选号优先。
func TestStickyAllocRespectsPrefer(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "low", AccessToken: "a1"})
	p.Add(&auth.Auth{UID: "high", AccessToken: "a2"})
	p.SetCredits("low", 50, 1000)
	p.SetCredits("high", 950, 1000)
	p.SetPrefer("ratio", -1)
	uids := p.WeightedAvailableUIDsForModelPriority("m", "cn", true)
	if len(uids) != 1 || uids[0] != "high" {
		t.Fatalf("新粘性分配应按选号优先只留最优账号，got %v", uids)
	}
}
