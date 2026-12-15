package upstream

import "testing"

// TestNormalizeReasoningEffortNoPerModelDowngrade 2026-10-25 实测后收敛：
// 上游只校验枚举值、不按模型限制档位，因此 max 必须原样出站（此前会被
// supportedEfforts 削成 xhigh/high）。
func TestNormalizeReasoningEffortNoPerModelDowngrade(t *testing.T) {
	for _, eff := range []string{"minimal", "low", "medium", "high", "xhigh", "max"} {
		obj := map[string]any{"model": "glm-5.2", "reasoning_effort": eff}
		normalizeReasoningEffort(obj)
		if got := obj["reasoning_effort"]; got != eff {
			t.Errorf("%s 被改写为 %v，不应按模型目录降级", eff, got)
		}
	}
}

// TestNormalizeReasoningEffortInvalid 非法值（拼错 / off）换成安全默认档，
// 避免上游 400（国内 11133 / 国际 11-128）。
func TestNormalizeReasoningEffortInvalid(t *testing.T) {
	for _, bad := range []string{"off", "bogus123", " MAX2 ", ""} {
		obj := map[string]any{"model": "deepseek-v4.1-flash", "reasoning_effort": bad}
		normalizeReasoningEffort(obj)
		if got := obj["reasoning_effort"]; got != defaultEffortOnInvalid {
			t.Errorf("%q → %v，want %s", bad, got, defaultEffortOnInvalid)
		}
	}
}

// TestNormalizeReasoningEffortCamelAndCase camelCase 字段与大小写归一。
func TestNormalizeReasoningEffortCamelAndCase(t *testing.T) {
	obj := map[string]any{"model": "glm-5.2", "reasoningEffort": "MAX"}
	normalizeReasoningEffort(obj)
	if got := obj["reasoningEffort"]; got != "max" {
		t.Errorf("camelCase 大写档位 → %v，want max", got)
	}
	// 未携带字段：不注入新键。
	obj2 := map[string]any{"model": "glm-5.2"}
	normalizeReasoningEffort(obj2)
	if _, ok := obj2["reasoning_effort"]; ok {
		t.Error("未携带 reasoning_effort 时不应注入")
	}
}

// TestEffortListingOfficialSet 官方 5.12.3 口径：supportedEfforts 原样透出，
// 为空表示只展示思考开关（不再扩成实测全集/静态兜底表）。
func TestEffortListingOfficialSet(t *testing.T) {
	got, def := EffortListing("cn", "glm-5.2", []string{"high", "xhigh"}, "high")
	if len(got) != 2 || got[0] != "high" || got[1] != "xhigh" {
		t.Fatalf("efforts=%v，want [high xhigh]", got)
	}
	if def != "high" {
		t.Errorf("default=%q，want high", def)
	}

	// 远端默认档优先（即使不在列表内也按官方原样透出默认）。
	if _, def := EffortListing("global", "deepseek-v4.1-flash", []string{"high"}, "max"); def != "max" {
		t.Errorf("远端 default 未生效：%q", def)
	}

	// supportedEfforts 为空 → 不输出档位列表（只保留 default 播放给调用方展示）。
	if e, d := EffortListing("cn", "fast-model", nil, "medium"); e != nil || d != "medium" {
		t.Errorf("空档位应返回 nil/medium，got %v/%q", e, d)
	}
	// 无任何信息 → 空。
	if e, d := EffortListing("cn", "no-such-model", nil, ""); e != nil || d != "" {
		t.Errorf("未知模型应返回 nil，got %v/%q", e, d)
	}
}
