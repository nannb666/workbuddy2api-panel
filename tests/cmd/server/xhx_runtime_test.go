package main

import (
	"testing"
)

func TestNewXHXRuntimeBuildsIsolatedStack(t *testing.T) {
	cfg := Default()
	cfg.Xiaohuanxiong.Enabled = true
	cfg.Xiaohuanxiong.AuthDir = t.TempDir()
	cfg.Xiaohuanxiong.StateFile = t.TempDir() + "/xhx-state.json"
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	rt, err := newXHXRuntime(cfg)
	if err != nil || rt == nil || rt.handler == nil || rt.pool == nil {
		t.Fatalf("runtime=%v err=%v", rt, err)
	}
}
