package pool

import (
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

func TestPoolRecordSessionStatusExposedInStatus(t *testing.T) {
	p := New("")
	a := &auth.Auth{UID: "u1", AccessToken: "at", Domain: "www.workbuddy.cn"}
	p.Add(a)
	now := time.Now().UTC()
	p.RecordSessionStatus("u1", SessionStatusInfo{Revoked: true, Reason: "session_revoked", Title: "已下线", RevokedAt: now})
	st, ok := p.Status("u1")
	if !ok || st.SessionStatus == nil || !st.SessionStatus.Revoked || st.SessionStatus.Reason != "session_revoked" {
		t.Fatalf("status = %+v", st.SessionStatus)
	}
	p.ClearSessionStatus("u1")
	st, _ = p.Status("u1")
	if st.SessionStatus != nil {
		t.Fatalf("session status not cleared: %+v", st.SessionStatus)
	}
}
