package upstream

import "testing"

// TestDesktopBuddyAppSequence513 5.13.2 的「发现应用」事件组：
// discover_click 无业务字段、enter_click.isFirstPage 必须是布尔 true。
func TestDesktopBuddyAppSequence513(t *testing.T) {
	events := DesktopBuddyAppSequence513("cb_test", "测试应用")
	if len(events) != 5 {
		t.Fatalf("events=%d want 5", len(events))
	}
	if got := events[0]["eventCode"]; got != "buddyapp_discover_click" {
		t.Fatalf("events[0]=%v", got)
	}
	if len(events[0]) != 1 {
		t.Fatalf("discover_click 只应带 eventCode: %v", events[0])
	}
	if _, has := events[0]["mode"]; has {
		t.Fatalf("5.13.2 载荷不应带 mode: %v", events[0])
	}
	enter := events[2]
	if enter["eventCode"] != "buddyapp_enter_click" {
		t.Fatalf("events[2]=%v", enter)
	}
	if v, ok := enter["isFirstPage"].(bool); !ok || !v {
		t.Fatalf("isFirstPage=%T %v want bool true", enter["isFirstPage"], enter["isFirstPage"])
	}
	if events[3]["buddyId"] != "cb_test" || events[3]["elementId"] != "cb_test" {
		t.Fatalf("auth_confirm_click=%v", events[3])
	}
}
