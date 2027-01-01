package upstream

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

func TestModelQuotasCatalogAndBatches(t *testing.T) {
	var batches [][]string
	c := testClient(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v2/enterprises/personal/models"):
			if got := r.Header.Get("Authorization"); got != "Bearer at" {
				t.Fatalf("catalog auth=%q", got)
			}
			if got := r.Header.Get("X-User-Id"); got != "u1" {
				t.Fatalf("catalog uid=%q", got)
			}
			if got := r.Header.Get("X-Domain"); got != "www.workbuddy.cn" {
				t.Fatalf("catalog domain=%q", got)
			}
			models := make([]map[string]string, 0, 25)
			for i := 0; i < 23; i++ {
				models = append(models, map[string]string{"id": "m" + string(rune('a'+i))})
			}
			models = append(models, map[string]string{"id": "deepseek-v4.1-flash"}, map[string]string{"id": "hy4.1-flash"})
			b, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"models": models}})
			return jsonResp(200, string(b)), nil
		case strings.HasSuffix(r.URL.Path, "/v2/chat/rate-limit/progress"):
			var body struct {
				Models []string `json:"models"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("progress body: %v", err)
			}
			batches = append(batches, body.Models)
			has := map[string]bool{}
			for _, id := range body.Models {
				has[id] = true
			}
			var rows []map[string]any
			if has["deepseek-v4.1-flash"] {
				rows = append(rows, map[string]any{"model": "deepseek-v4.1-flash", "percent": 27, "reset_at": "1798781176", "status": "normal"})
			}
			if has["hy4.1-flash"] {
				rows = append(rows, map[string]any{"model": "hy4.1-flash", "percent": 0, "reset_at": 1798807209, "status": "normal"})
			}
			b, _ := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"models": rows}})
			return jsonResp(200, string(b)), nil
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
			return nil, nil
		}
	})
	a := &auth.Auth{AccessToken: "at", UID: "u1", Domain: "www.workbuddy.cn"}
	rows, err := c.ModelQuotas(context.Background(), a)
	if err != nil {
		t.Fatalf("ModelQuotas: %v", err)
	}
	if len(batches) != 2 || len(batches[0]) != 20 || len(batches[1]) != 5 {
		t.Fatalf("batches=%v", batches)
	}
	if len(rows) != 2 || rows[0].RemainPercent != 73 || rows[1].RemainPercent != 100 {
		t.Fatalf("rows=%+v", rows)
	}
	if rows[0].ResetAt != 1798781176 {
		t.Fatalf("string reset_at parse=%d", rows[0].ResetAt)
	}
}

func TestModelQuotasGlobalUsesConsoleCatalog(t *testing.T) {
	var sawV2Catalog bool
	c := testClient(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/v2/enterprises/personal/models"):
			sawV2Catalog = true
			return jsonResp(404, `{"error_msg":"404 Route Not Found"}`), nil
		case strings.HasSuffix(r.URL.Path, "/console/enterprises/personal/models"):
			return jsonResp(200, `{"code":0,"data":{"models":[
				{"id":"deepseek-v4.1-flash"},{"id":"hy4.1-flash"}
			]}}`), nil
		case strings.HasSuffix(r.URL.Path, "/v2/chat/rate-limit/progress"):
			return jsonResp(200, `{"code":0,"data":{"models":[
				{"model":"deepseek-v4.1-flash","percent":83,"reset_at":1798864393,"shared_models":["enhance-1.0"],"status":"normal"},
				{"model":"max-model","percent":0,"reset_at":0,"status":"normal"}
			]}}`), nil
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
			return nil, nil
		}
	})
	c.GlobalEnabled = true
	c.ChatBaseGlobal = "https://global.example"
	a := &auth.Auth{AccessToken: "at", UID: "u1", Domain: "www.workbuddy.ai"}
	rows, err := c.ModelQuotas(context.Background(), a)
	if err != nil {
		t.Fatalf("ModelQuotas global: %v", err)
	}
	if sawV2Catalog {
		t.Fatal("global 不应先打 /v2 模型目录（该路径在 global 是 404）")
	}
	if len(rows) != 1 || rows[0].RemainPercent != 17 || len(rows[0].SharedModels) != 1 {
		t.Fatalf("global rows=%+v", rows)
	}
}
