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
