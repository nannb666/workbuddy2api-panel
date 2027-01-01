package panel

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
)

func TestOverviewCreditsOnlyHealthyAccounts(t *testing.T) {
	e := upgNewEnv(t, upgSeed{uid: "u1", credits: 100}, upgSeed{uid: "u2", credits: 50}, upgSeed{uid: "u3", credits: 70})
	e.pool.Cooldown("u2", pool.CoolSoft, time.Hour, "429")
	e.pool.Disable("u3", "test disable")
	req := httptest.NewRequest("GET", "/panel/api/overview", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	rr := httptest.NewRecorder()
	e.panel.ServeHTTP(rr, req)
	var ov struct {
		Available int64 `json:"credits_available"`
		Total     int64 `json:"credits_available_total"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Available != 100 {
		t.Fatalf("credits_available=%d want 100 (only healthy u1)", ov.Available)
	}
}

// TestOverviewCreditsEstimated 每笔 usage.credit 扣减后，overview 的
// credits_available_estimated / accounts[].credits_estimated 立即给出两位小数估算值。
func TestOverviewCreditsEstimated(t *testing.T) {
	e := upgNewEnv(t, upgSeed{uid: "u1", credits: 100})
	e.pool.NoteModelCost("u1", "m", 0.3, 1000)
	req := httptest.NewRequest("GET", "/panel/api/overview", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	rr := httptest.NewRecorder()
	e.panel.ServeHTTP(rr, req)
	var ov struct {
		Estimated float64 `json:"credits_available_estimated"`
		Accounts  []struct {
			Credits          int64   `json:"credits"`
			CreditsEstimated float64 `json:"credits_estimated"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if ov.Estimated < 99.69 || ov.Estimated > 99.71 {
		t.Fatalf("credits_available_estimated=%v want 99.7", ov.Estimated)
	}
	if len(ov.Accounts) != 1 || ov.Accounts[0].Credits != 100 || ov.Accounts[0].CreditsEstimated < 99.69 {
		t.Fatalf("accounts=%+v want credits=100 credits_estimated=99.7", ov.Accounts)
	}
}
