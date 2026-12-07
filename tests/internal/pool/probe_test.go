package pool

import (
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// 探活成功只清冷却/熔断，不动人工禁用；DisabledReason 能读到原因。
func TestClearPenaltiesKeepsDisabled(t *testing.T) {
	p := New("")
	a := &auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999}
	p.Add(a)
	p.Disable("u1", "401 unauthorized (billing)")
	if d, r := p.DisabledReason("u1"); !d || !strings.Contains(r, "401") {
		t.Fatalf("disabled=%v reason=%q", d, r)
	}
	p.ClearPenalties("u1")
	if d, _ := p.DisabledReason("u1"); !d {
		t.Fatal("ClearPenalties 不应解除禁用")
	}
	p.Revive("u1")
	if d, _ := p.DisabledReason("u1"); d {
		t.Fatal("Revive 后应解禁")
	}
}

// 手动解除模型锁：清掉该模型在所有账号上的负缓存。
func TestUnlockModelLocks(t *testing.T) {
	p := New("")
	p.Add(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999})
	p.BlockModelBackoff("u1", "glm-5.2", "11102 model not found")
	if n := p.UnlockModelLocks("glm-5.2"); n != 1 {
		t.Fatalf("cleared=%d want 1", n)
	}
	if n := p.UnlockModelLocks("glm-5.2"); n != 0 {
		t.Fatalf("second clear=%d want 0", n)
	}
}
