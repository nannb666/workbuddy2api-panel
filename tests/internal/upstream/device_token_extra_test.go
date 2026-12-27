package upstream

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// 2KB 的 v3 令牌（真机约 1.2KB）必须能通过，旧 1KB 上限会误拒。
func TestDeviceTokenAcceptsLongV3Token(t *testing.T) {
	dir := t.TempDir()
	fp := filepath.Join(dir, "device_token")
	tok := "v3:" + strings.Repeat("a", 2000)
	if err := os.WriteFile(fp, []byte(tok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clearDeviceTokenFileCache()
	c := &Client{DeviceTokenFile: fp}
	if got := c.resolveDeviceToken(&auth.Auth{UID: "u1"}); got != tok {
		t.Fatalf("len=%d want %d", len(got), len(tok))
	}
}

// 目录模式：按号严格隔离，缺号不回退；uid 空时读 default.txt。
func TestDeviceTokenDirectoryIsolation(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "u1.txt"), []byte("tok-u1"), 0o600)
	os.WriteFile(filepath.Join(dir, "default.txt"), []byte("tok-default"), 0o600)
	clearDeviceTokenFileCache()
	c := &Client{DeviceTokenFile: dir, DeviceToken: "tok-config"}
	if got := c.resolveDeviceToken(&auth.Auth{UID: "u1"}); got != "tok-u1" {
		t.Fatalf("u1=%q", got)
	}
	if got := c.resolveDeviceToken(&auth.Auth{UID: "u2"}); got != "" {
		t.Fatalf("u2=%q want empty (no cross-account fallback)", got)
	}
	if got := c.LoginDeviceToken(); got != "tok-default" {
		t.Fatalf("default=%q", got)
	}
}

// 按号内存推送优先于文件/配置；TTL 过期后失效。
func TestDeviceTokenPushPriorityAndTTL(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "u1.txt"), []byte("tok-file"), 0o600)
	clearDeviceTokenFileCache()
	c := &Client{DeviceTokenFile: dir}
	if err := c.SetAccountDeviceToken("u1", "tok-push", time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := c.resolveDeviceToken(&auth.Auth{UID: "u1"}); got != "tok-push" {
		t.Fatalf("got=%q", got)
	}
	c.ClearAccountDeviceToken("u1")
	if got := c.resolveDeviceToken(&auth.Auth{UID: "u1"}); got != "tok-file" {
		t.Fatalf("fallback=%q", got)
	}
	if _, err := normalizeDeviceToken("bad\ntoken"); err == nil {
		t.Fatal("newline token must be rejected")
	}
}
