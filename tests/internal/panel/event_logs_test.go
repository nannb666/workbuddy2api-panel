package panel

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// 请求事件大屏的静态契约：独立 `.event-table` 14 列，不能用旧的 #reqBody 10 列表。
func TestEventLogsMarkup(t *testing.T) {
	p := newTestPanel()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest("GET", "/panel/", nil))
	body := rec.Body.String()

	for _, need := range []string{
		`class="event-tbl-wrap"`, `<table class="event-table">`, `id="eventTableBody"`,
		`id="eventFilterModel"`, `id="eventFilterAccount"`, `id="eventFilterStatus"`,
		`id="eventFilterEffort"`, `id="eventFilterLimit"`, `id="btnEventRefresh"`,
		`id="evCtxVeil"`, `id="evCtxBody"`, `id="evCtxHint"`,
	} {
		if !strings.Contains(body, need) {
			t.Errorf("missing %s", need)
		}
	}
	if strings.Contains(body, `id="reqBody"`) || strings.Contains(body, `id="reqOutcome"`) {
		t.Error("old request record table markup should be gone")
	}
	start := strings.Index(body, `<table class="event-table">`)
	if start < 0 {
		t.Fatal("event-table not found")
	}
	end := strings.Index(body[start:], "</table>")
	if end < 0 {
		t.Fatal("event-table closing tag not found")
	}
	block := body[start : start+end]
	if n := strings.Count(block, "<th "); n != 14 {
		t.Errorf("event-table th count = %d, want 14", n)
	}
	if strings.Contains(block, ">积分</th>") {
		t.Error("event-table should not have a separate 积分 column")
	}
	if !strings.Contains(block, "当前号此模型剩余") {
		t.Error("event-table missing 当前号此模型剩余 column")
	}
}

// 移动端必须保留“表内左右滑动”：.event-tbl-wrap 自身滚动，且不被 mobile.css 的
// .tbl-wrap / .acc 卡片化规则命中。
func TestEventLogsMobileSwipe(t *testing.T) {
	p := newTestPanel()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest("GET", "/panel/", nil))
	body := rec.Body.String()
	for _, need := range []string{
		".event-tbl-wrap { width: 100%; max-height: 70vh; overflow: auto; -webkit-overflow-scrolling: touch; }",
		".event-table { width: 100%; min-width: 1480px;",
		"position: sticky; top: 0; z-index: 1;",
	} {
		if !strings.Contains(body, need) {
			t.Errorf("missing mobile-swipe CSS: %s", need)
		}
	}
	mobile, err := os.ReadFile("mobile.css")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mobile), ".event-table") || strings.Contains(string(mobile), ".event-tbl-wrap") {
		t.Error("mobile.css must not cardify or kill scrolling for the event table")
	}
}
