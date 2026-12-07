package upstream

import "testing"

// 401 分类：带 12153 业务码 → sessionDead（沿用原语义）；
// 无业务信封的 HTML 401（APISIX 授权页）→ unauthorized（禁用等重登）。
func TestClassify401Unauthorized(t *testing.T) {
	if k := Classify(401, "<html><head><title>401 Authorization Required</title></head></html>"); k != ErrUnauthorized {
		t.Fatalf("html 401 kind=%v want unauthorized", k)
	}
	if k := Classify(401, `{"code":12153,"msg":"offline session expired"}`); k != ErrSessionDead {
		t.Fatalf("12153 kind=%v want session_dead", k)
	}
}
