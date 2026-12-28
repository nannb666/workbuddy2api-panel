package main

import (
	"strings"
	"testing"
	"time"
)

func TestTaskPacingConfigDefaultsAndValidation(t *testing.T) {
	c := Default()
	if err := c.normalize(); err != nil {
		t.Fatal(err)
	}
	if c.TaskSlotJitterDur != 5*time.Minute || c.TaskKindStaggerDur != 10*time.Second ||
		c.TaskAccountDelayDur != 2*time.Second || c.TaskAccountJitterDur != 3*time.Second {
		t.Fatalf("task pacing defaults = %v %v %v %v", c.TaskSlotJitterDur, c.TaskKindStaggerDur, c.TaskAccountDelayDur, c.TaskAccountJitterDur)
	}
	z, err := ParseConfig([]byte(`{"schedule":{"task_slot_jitter":"0","task_kind_stagger":"0","task_account_delay":"0","task_account_jitter":"0"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if z.TaskSlotJitterDur != 0 || z.TaskKindStaggerDur != 0 || z.TaskAccountDelayDur != 0 || z.TaskAccountJitterDur != 0 {
		t.Fatalf("0 should disable pacing: %+v", z.Schedule)
	}
	if _, err := ParseConfig([]byte(`{"schedule":{"task_slot_jitter":"60m"}}`)); err == nil || !strings.Contains(err.Error(), "task_slot_jitter") {
		t.Fatalf("60m should be rejected: %v", err)
	}
}
