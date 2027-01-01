package server

import (
	"net/http"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

func TestStickyFailurePreserveModes(t *testing.T) {
	mk := func(kind upstream.ErrKind, status int) error {
		return &upstream.Error{Kind: kind, Status: status, Msg: kind.String()}
	}
	cases := []struct {
		name string
		mode string
		err  error
		want bool
	}{
		{"any 5xx preserve", "any", mk(upstream.ErrServer, http.StatusInternalServerError), true},
		{"any waf preserve", "any", mk(upstream.ErrWafBlock, http.StatusForbidden), true},
		{"any 11140 preserve", "any", mk(upstream.ErrAccountFault, http.StatusForbidden), true},
		{"any 429 rebind", "any", mk(upstream.ErrSoftRate, http.StatusTooManyRequests), false},
		{"any 11102 rebind", "any", mk(upstream.ErrModelBlocked, http.StatusNotFound), false},
		{"any 401 rebind", "any", mk(upstream.ErrUnauthorized, http.StatusUnauthorized), false},
		{"any 402 rebind", "any", mk(upstream.ErrHardCredit, http.StatusPaymentRequired), false},
		{"quota 429 preserve", "quota", mk(upstream.ErrSoftRate, http.StatusTooManyRequests), true},
		{"quota 11102 preserve", "quota", mk(upstream.ErrModelBlocked, http.StatusNotFound), true},
		{"quota 401 rebind", "quota", mk(upstream.ErrUnauthorized, http.StatusUnauthorized), false},
		{"quota 402 rebind", "quota", mk(upstream.ErrHardCredit, http.StatusPaymentRequired), false},
		{"never 401 preserve", "never", mk(upstream.ErrUnauthorized, http.StatusUnauthorized), true},
		{"never 402 preserve", "never", mk(upstream.ErrHardCredit, http.StatusPaymentRequired), true},
	}
	for _, tc := range cases {
		live := livecfg.Snapshot{StickyRebindOn: tc.mode}
		if got := stickyFailurePreserve(tc.err, live); got != tc.want {
			t.Errorf("%s: preserve=%v want %v", tc.name, got, tc.want)
		}
	}
}
