package scheduler

import (
	"testing"
	"time"
)

func TestPresenceIntervalClamp(t *testing.T) {
	if got := presenceInterval(0); got != 30*time.Second {
		t.Fatalf("0 => %v want 30s", got)
	}
	if got := presenceInterval(5); got != 10*time.Second {
		t.Fatalf("5 => %v want 10s", got)
	}
	if got := presenceInterval(1800); got != 1800*time.Second {
		t.Fatalf("1800 => %v", got)
	}
	if got := presenceInterval(999999); got != time.Hour {
		t.Fatalf("huge => %v want 1h", got)
	}
}

func TestPresenceBackoff(t *testing.T) {
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for i, w := range want {
		if got := presenceBackoff(i + 1); got != w {
			t.Fatalf("failures=%d got %v want %v", i+1, got, w)
		}
	}
}
