package panel

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelQuotaUIMarkup(t *testing.T) {
	p := newTestPanel()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest("GET", "/panel/", nil))
	body := rec.Body.String()
	for _, need := range []string{
		`data-view="modelquotas"`, `id="view-modelquotas"`, `id="mqCards"`, `id="mqAlerts"`,
		`id="mqVeil"`, `id="mqBody"`, `id="btnMqRefresh"`, `id="btnMqClose"`,
		`id="mqModelFilter"`, `全部模型`,
	} {
		if !strings.Contains(body, need) {
			t.Errorf("model quota page missing %s", need)
		}
	}
}

func TestModelQuotaUIScriptWiring(t *testing.T) {
	p := newTestPanel()
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, httptest.NewRequest("GET", "/panel/app.js", nil))
	body := rec.Body.String()
	for _, need := range []string{
		`data-a="modelquota"`, `openModelQuotaModal`, `loadModelQuotas`, `model_quotas`, `/model_quota`,
		`mqModelFilter`, `mqPopulateModelFilter`, `mqFilteredAccounts`, `mqRenderModelQuotas`,
	} {
		if !strings.Contains(body, need) {
			t.Errorf("model quota ui script missing %s", need)
		}
	}
}
