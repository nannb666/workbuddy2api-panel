package panel

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// 排序保存接口：只提交 panel.account_sort 这一小段给 SaveConfig（main 侧负责与
// 现有配置深合并 + 校验 + 落盘），接口把落盘后的真实值回显给前端。
func TestAccountSortEndpoint(t *testing.T) {
	var savedRaw string
	var p *Panel
	p = New(Config{
		Version: "test",
		APIKey:  "test-key",
		SaveConfig: func(raw []byte) ([]string, error) {
			savedRaw = string(raw)
			// 模拟 main.saveConfig 的热应用回调：落盘后更新面板内存镜像。
			p.SetAccountSort(AccountSort{Key: "credits", Dir: -1})
			return nil, nil
		},
	})
	req := httptest.NewRequest("PUT", "/panel/api/panel/account_sort",
		strings.NewReader(`{"key":"credits","dir":-1}`))
	req.Header.Set("Authorization", "Bearer test-key")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 提交内容必须只有 panel.account_sort，不能把整份配置写回去。
	if !strings.Contains(savedRaw, `"account_sort"`) || strings.Contains(savedRaw, `"listen"`) {
		t.Fatalf("unexpected saved payload: %s", savedRaw)
	}
	if !strings.Contains(rec.Body.String(), `"key":"credits"`) {
		t.Fatalf("response should echo stored sort: %s", rec.Body.String())
	}
	if s := p.AccountSort(); s.Key != "credits" || s.Dir != -1 {
		t.Fatalf("panel sort mirror = %+v, want credits/-1", s)
	}
}

// 没注入 SaveConfig（配置接口不可用）时必须 501，而不是静默成功。
func TestAccountSortEndpointNotAvailable(t *testing.T) {
	p := New(Config{Version: "test", APIKey: "test-key"})
	req := httptest.NewRequest("PUT", "/panel/api/panel/account_sort",
		strings.NewReader(`{"key":"credits","dir":-1}`))
	req.Header.Set("Authorization", "Bearer test-key")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 501 {
		t.Fatalf("status=%d want 501; body=%s", rec.Code, rec.Body.String())
	}
}

// 非法 JSON 必须 400，且不调用 SaveConfig。
func TestAccountSortEndpointBadBody(t *testing.T) {
	called := false
	p := New(Config{
		Version: "test",
		APIKey:  "test-key",
		SaveConfig: func(raw []byte) ([]string, error) {
			called = true
			return nil, nil
		},
	})
	req := httptest.NewRequest("PUT", "/panel/api/panel/account_sort", strings.NewReader(`{`))
	req.Header.Set("Authorization", "Bearer test-key")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("status=%d want 400; body=%s", rec.Code, rec.Body.String())
	}
	if called {
		t.Fatal("SaveConfig should not be called on bad body")
	}
}
