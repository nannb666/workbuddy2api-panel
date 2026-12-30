package main

import "testing"

func TestDeviceTokenSDKSwitchDefaultOff(t *testing.T) {
	c := Default()
	if c.Upstream.DeviceTokenSDKEnabled {
		t.Fatal("SDK 取票开关默认必须关闭")
	}
	dirOnly, err := ParseConfig([]byte(`{"upstream":{"device_token_sdk_dir":"/sdk"}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if dirOnly.Upstream.DeviceTokenSDKEnabled {
		t.Fatal("仅配置 SDK 目录不应自动开启取票")
	}
	enabled, err := ParseConfig([]byte(`{"upstream":{"device_token_sdk_dir":"/sdk","device_token_sdk_enabled":true}}`))
	if err != nil {
		t.Fatalf("parse enabled: %v", err)
	}
	if !enabled.Upstream.DeviceTokenSDKEnabled {
		t.Fatal("显式开启后开关应为 true")
	}
}
