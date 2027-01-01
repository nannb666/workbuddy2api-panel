package upstream

import (
	"net/http"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// TestFetchV3ConfigModelRateLimitCap 解析官方 ModelRateLimitCap 免费→付费映射：
// 只收 allowPaidSwitch=true 的条目，并按 realm 分桶。
func TestFetchV3ConfigModelRateLimitCap(t *testing.T) {
	c := testClient(func(r *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(r.URL.Path, "/v3/config") {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return jsonResp(200, `{"code":0,"data":{
			"models":[{"id":"hy4.1-flash","name":"Hy4.1 flash"},{"id":"hy4.1-flash-paid","name":"Hy4.1 flash"}],
			"agents":[{"name":"cli","models":["hy4.1-flash","hy4.1-flash-paid"]}],
			"productFeaturesConfig":{"ModelRateLimitCap":{"lines":[
				{"displayName":"Hy4.1 flash","freeId":"hy4.1-flash","paidId":"hy4.1-flash-paid","allowPaidSwitch":true},
				{"displayName":"blocked","freeId":"x-free","paidId":"x-paid","allowPaidSwitch":false}
			]}}
		}}`), nil
	})
	a := &auth.Auth{UID: "u1", AccessToken: "at"}
	if _, err := c.fetchV3Config(a, ""); err != nil {
		t.Fatalf("fetchV3Config: %v", err)
	}
	if got := c.ModelRateLimitPaid("cn", "hy4.1-flash"); got != "hy4.1-flash-paid" {
		t.Fatalf("ModelRateLimitPaid=%q want hy4.1-flash-paid", got)
	}
	if got := c.ModelRateLimitPaid("cn", "x-free"); got != "" {
		t.Fatalf("allowPaidSwitch=false 不应入库，got %q", got)
	}
	if got := c.ModelRateLimitPaid("global", "hy4.1-flash"); got != "" {
		t.Fatalf("realm 分桶失效，got %q", got)
	}
}
