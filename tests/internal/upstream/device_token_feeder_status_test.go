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
	if st.Enabled != true || st.SDKDir != "/tmp/sdk" {
		t.Fatalf("enabled/sdk = %+v", st)
	}
	if err := (&Client{}).TriggerDeviceTokenFeederNow(); err == nil {
		t.Fatal("未配置 SDK 目录时立即获取应报错")
	}
}
