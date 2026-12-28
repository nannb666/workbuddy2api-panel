package auth

import (
	"encoding/base64"
	"testing"
)

// mustJWT 用给定 payload 拼一个最小 JWT（header.payload.signature）。
func mustJWT(t *testing.T, payload string) string {
	t.Helper()
	return "hdr." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".sig"
}

// token_source=enterprise_switch 只是授权流程标记，个人号的 JWT 也普遍带它；
// 不能据此把账号判成企业版，企业能力只看 enterpriseId。
func TestEnterpriseSwitchClaimDoesNotGatePersonalGrowth(t *testing.T) {
	a := &Auth{UID: "u1", AccessToken: mustJWT(t, `{"sub":"u1","token_source":"enterprise_switch"}`)}
	if a.IsEnterprise() {
		t.Fatal("仅 token_source=enterprise_switch 不应判成企业版")
	}
	if !a.SupportsPersonalGrowth() {
		t.Fatal("带 enterprise_switch 声明的个人号应支持个人成长")
	}

	e := &Auth{UID: "u2", EnterpriseID: "ent-1"}
	if e.SupportsPersonalGrowth() {
		t.Fatal("enterpriseId 非空的企业版不应支持个人成长")
	}
}
