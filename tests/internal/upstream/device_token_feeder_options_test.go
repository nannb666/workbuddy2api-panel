package upstream

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDeviceTokenHelper5132Options 静态校验辅助脚本的关键调用参数。
func TestDeviceTokenHelper5132Options(t *testing.T) {
	for _, want := range []string{
		"includesOutdatedMessage: true",
		"TURING_PUMP_PATH",
		"binding.configure(Number(channelId), productName, productVersion, false)",
		"setInterval(() => { try { pump(); } catch {} }, 15)",
	} {
		if !strings.Contains(deviceTokenHelperJS, want) {
			t.Errorf("辅助脚本缺少 %q", want)
		}
	}
}

// TestPumpSourceHasBothPlatforms 校验 Windows 与 macOS 的消息泵都已内置。
func TestPumpSourceHasBothPlatforms(t *testing.T) {
	if !strings.Contains(deviceTokenWinPumpSource, "PeekMessageW") {
		t.Error("Windows 泵缺少 PeekMessageW")
	}
	if !strings.Contains(deviceTokenCFPumpSource, "CFRunLoopRunInMode") {
		t.Error("macOS 泵缺少 CFRunLoopRunInMode")
	}
}

// TestDomesticSDKVariantValidation 区域标记存在时必须是唯一的 domestic；旧版缺失兼容。
func TestDomesticSDKVariantValidation(t *testing.T) {
	const domestic = `{"variant":"domestic"}`
	for _, tc := range []struct {
		name   string
		marker string
		wantOK bool
	}{
		{"legacy-missing", "", true},
		{"domestic", domestic, true},
		{"international", `{"variant":"international"}`, false},
		{"corrupt", `{broken`, false},
		{"missing-field", `{}`, false},
		{"repeated", `{"variant":"international","variant":"domestic"}`, false},
		{"trailing", `{"variant":"domestic"}{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.marker != "" {
				if err := os.WriteFile(filepath.Join(dir, "turing-sdk-variant.json"), []byte(tc.marker), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			err := checkDomesticSDKVariant(dir)
			if tc.wantOK && err != nil {
				t.Fatalf("want ok, got %v", err)
			}
			if !tc.wantOK && err == nil {
				t.Fatal("want error")
			}
		})
	}
}

// TestFetchDeviceTokenViaSDKWithNode 用真实 node 跑通内嵌辅助脚本，验证
// configure 关闭钥匙串、includesOutdatedMessage=true 与令牌解析。
func TestFetchDeviceTokenViaSDKWithNode(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("本机没有 node")
	}
	sdk := t.TempDir()
	js := `module.exports = {
  isSupported: () => true,
  configure: (channel, product, version, keychain) => {
    if (keychain !== false) throw new Error('keychain flag missing');
  },
  fetchDeviceToken: async (opts) => {
    if (opts.includesOutdatedMessage !== true || opts.includesDeviceInfo !== true) throw new Error('bad opts');
    return 'v3:from-node';
  },
};`
	if err := os.WriteFile(filepath.Join(sdk, "index.cjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := (&Client{}).fetchDeviceTokenViaSDK(context.Background(), "", sdk, "5.13.2")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if got != "v3:from-node" {
		t.Fatalf("token=%q", got)
	}
}

// TestFeederDisabledDoesNotFetch 即使配置了目录，开关关闭时 tick 不会启动取票。
func TestFeederDisabledDoesNotFetch(t *testing.T) {
	c := &Client{DeviceTokenSDKDir: "/path/not/read/when/disabled"}
	c.tryDeviceTokenFeeder(context.Background())
	st := c.DeviceTokenStatus()
	if st.Auto == nil {
		t.Fatal("配置目录后状态应存在")
	}
	if st.Auto.Enabled || st.Auto.LastAttemptAt != "" || st.Auto.LastError != "" {
		t.Fatalf("开关关闭时不应取票: %+v", st.Auto)
	}
}
