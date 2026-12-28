package pool

import (
	"testing"

	xhxauth "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
)

func TestXHXPoolConcurrencyDefaultsAndOverride(t *testing.T) {
	p := New("")
	p.Add(&xhxauth.Auth{Data: xhxauth.Data{UID: "u1", AccessToken: "at"}})
	st, ok := p.Status("u1")
	if !ok || st.ConcurrencyLimit != 3 || st.Concurrency != 0 {
		t.Fatalf("default concurrency=%d/%d ok=%v", st.Concurrency, st.ConcurrencyLimit, ok)
	}
	if got := p.SetAccountConcurrency("u1", 5); !got {
		t.Fatal("SetAccountConcurrency false")
	}
	for i := 0; i < 5; i++ {
		if !p.Acquire("u1") {
			t.Fatalf("acquire %d failed", i)
		}
	}
	if p.Acquire("u1") {
		t.Fatal("acquire beyond 5 allowed")
	}
	st, _ = p.Status("u1")
	if st.Concurrency != 5 || st.ConcurrencyLimit != 5 {
		t.Fatalf("status concurrency=%d/%d", st.Concurrency, st.ConcurrencyLimit)
	}
}
