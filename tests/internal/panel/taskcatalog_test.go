package panel

import "testing"

// 任务目录完整性：auto 能力必须有执行函数，manual/desktop 不得有执行函数，
// 且任务码唯一——防止以后加任务时只登记不实现、或实现漏登记。
func TestTaskCatalogConsistency(t *testing.T) {
	cat := TaskCatalog()
	if len(cat) == 0 {
		t.Fatal("空目录")
	}
	seen := map[string]bool{}
	auto := 0
	for _, v := range cat {
		if v.Code == "" || v.Name == "" {
			t.Fatalf("条目缺 code/name: %+v", v)
		}
		if seen[v.Code] {
			t.Fatalf("任务码重复: %s", v.Code)
		}
		seen[v.Code] = true
		switch v.Capability {
		case CapAuto:
			auto++
			if autoActionFor(v.Code) == nil {
				t.Fatalf("auto 任务 %s 没有执行函数", v.Code)
			}
		case CapManual, CapDesktop:
			if autoActionFor(v.Code) != nil {
				t.Fatalf("%s 标为 %s 却注册了自动执行函数", v.Code, v.Capability)
			}
		default:
			t.Fatalf("%s 能力值非法: %q", v.Code, v.Capability)
		}
	}
	if auto == 0 {
		t.Fatal("没有任何可自动任务")
	}
	// 上线前必须覆盖的关键任务（少一个都说明目录被误删）。
	for _, code := range []string{"chat_5", "first_buddy", "Buddy_APP_Click", "skill_share", "expert_use_maidehao", "WorkBuddy_Valorant"} {
		if !seen[code] {
			t.Fatalf("关键任务缺失: %s", code)
		}
	}
	// 人工任务必须登记（否则前端会把它当"官方新任务"）。
	for _, code := range []string{"wb_finder_follow", "Expert_Philanthropy"} {
		if !seen[code] {
			t.Fatalf("人工任务未登记: %s", code)
		}
	}
}
