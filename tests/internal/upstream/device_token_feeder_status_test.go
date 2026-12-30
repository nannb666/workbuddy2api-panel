package upstream

import "testing"

func TestDeviceTokenAutoStatusTimingFields(t *testing.T) {
	c := &Client{DeviceTokenSDKDir: "/tmp/sdk"}
	st := c.deviceTokenAutoStatus()
	if st == nil {
		t.Fatal("status nil")
	}
	if st.IntervalSeconds != 240 || st.RetrySeconds != 60 || st.TimeoutSeconds != 120 ||
		st.PushTTLSeconds != 900 || st.PollSeconds != 15 {
		t.Fatalf("timing fields = %+v", st)
	}
	if st.Enabled {
		t.Fatalf("仅配置目录、未开启开关时不应视为已启用: %+v", st)
	}
	if !st.Configured || st.SDKDir != "/tmp/sdk" {
		t.Fatalf("configured/sdk = %+v", st)
	}
	if err := c.TriggerDeviceTokenFeederNow(); err == nil {
		t.Fatal("开关关闭时立即获取应报错")
	}
	c.DeviceTokenSDKEnabled = true
	if got := c.deviceTokenAutoStatus(); got == nil || !got.Enabled {
		t.Fatalf("开启后应视为已启用: %+v", got)
	}
	if err := (&Client{}).TriggerDeviceTokenFeederNow(); err == nil {
		t.Fatal("未开启 SDK 取票时立即获取应报错")
	}
}
