package panel

import "testing"

func TestConfigEnvLocksDeviceTokenPaths(t *testing.T) {
	t.Setenv("WB2A_DEVICE_TOKEN_SDK_DIR", "/sdk")
	t.Setenv("WB2A_DEVICE_TOKEN_NODE", "/node")
	t.Setenv("WB2A_DEVICE_TOKEN_SDK_ENABLED", "true")
	got := configEnvLocks()
	if got["upstream.device_token_sdk_dir"] != "WB2A_DEVICE_TOKEN_SDK_DIR" {
		t.Fatalf("sdk dir lock missing: %v", got)
	}
	if got["upstream.device_token_node"] != "WB2A_DEVICE_TOKEN_NODE" {
		t.Fatalf("node lock missing: %v", got)
	}
	if got["upstream.device_token_sdk_enabled"] != "WB2A_DEVICE_TOKEN_SDK_ENABLED" {
		t.Fatalf("sdk enabled lock missing: %v", got)
	}
}
