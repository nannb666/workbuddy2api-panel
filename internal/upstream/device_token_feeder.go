// device_token_feeder.go 内置 X-Device-Token 供给器：
// 定时拉起用户挂载的官方 WorkBuddy 桌面端 turing-sdk（Windows 原生或 Linux Wine），
// 取一枚 v3 令牌写进进程内存里的全局推送槽位。SDK/Node 不打包进镜像，由用户挂载。
package upstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	deviceTokenFeederPoll       = 15 * time.Second
	deviceTokenFeederInterval   = 4 * time.Minute
	deviceTokenFeederRetry      = time.Minute
	deviceTokenFeederTimeout    = 120 * time.Second
	deviceTokenFeederPushTTL    = 15 * time.Minute
	deviceTokenFeederChannel    = 109144
	deviceTokenFeederProduct    = "WorkBuddy"
	deviceTokenFeederProductVer = "5.13.2"
)

// DeviceTokenAutoStatus 内置供给器的脱敏状态（不含令牌正文）。
type DeviceTokenAutoStatus struct {
	Enabled         bool   `json:"enabled"`
	SDKDir          string `json:"sdk_dir,omitempty"`
	Node            string `json:"node,omitempty"`
	LastAttemptAt   string `json:"last_attempt_at,omitempty"`
	LastSuccessAt   string `json:"last_success_at,omitempty"`
	NextAttemptAt   string `json:"next_attempt_at,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	IntervalSeconds int    `json:"interval_seconds"`
	RetrySeconds    int    `json:"retry_seconds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	PushTTLSeconds  int    `json:"push_ttl_seconds"`
	PollSeconds     int    `json:"poll_seconds"`
}

type deviceTokenFeeder struct {
	mu            sync.Mutex
	sdkDirSeen    string
	next          time.Time
	lastAttempt   time.Time
	lastSuccess   time.Time
	lastErr       string
	loggedSuccess bool
	running       bool
}

func formatFeederTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func (c *Client) deviceTokenAutoStatus() *DeviceTokenAutoStatus {
	if c == nil {
		return nil
	}
	o := c.Options()
	c.deviceTokenFeeder.mu.Lock()
	defer c.deviceTokenFeeder.mu.Unlock()
	if o.DeviceTokenSDKDir == "" && c.deviceTokenFeeder.lastAttempt.IsZero() {
		return nil
	}
	return &DeviceTokenAutoStatus{
		Enabled:         o.DeviceTokenSDKDir != "",
		SDKDir:          o.DeviceTokenSDKDir,
		Node:            o.DeviceTokenNode,
		LastAttemptAt:   formatFeederTime(c.deviceTokenFeeder.lastAttempt),
		LastSuccessAt:   formatFeederTime(c.deviceTokenFeeder.lastSuccess),
		NextAttemptAt:   formatFeederTime(c.deviceTokenFeeder.next),
		LastError:       c.deviceTokenFeeder.lastErr,
		IntervalSeconds: int(deviceTokenFeederInterval / time.Second),
		RetrySeconds:    int(deviceTokenFeederRetry / time.Second),
		TimeoutSeconds:  int(deviceTokenFeederTimeout / time.Second),
		PushTTLSeconds:  int(deviceTokenFeederPushTTL / time.Second),
		PollSeconds:     int(deviceTokenFeederPoll / time.Second),
	}
}

// RunDeviceTokenFeeder 后台循环；配置了 upstream.device_token_sdk_dir 才实际执行。
func (c *Client) RunDeviceTokenFeeder(ctx context.Context) {
	if c == nil {
		return
	}
	t := time.NewTicker(deviceTokenFeederPoll)
	defer t.Stop()
	for {
		c.tryDeviceTokenFeeder(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Client) tryDeviceTokenFeeder(ctx context.Context) {
	o := c.Options()
	sdkDir := strings.TrimSpace(o.DeviceTokenSDKDir)
	if sdkDir == "" {
		return
	}
	now := time.Now()
	c.deviceTokenFeeder.mu.Lock()
	if c.deviceTokenFeeder.sdkDirSeen != sdkDir {
		c.deviceTokenFeeder.sdkDirSeen = sdkDir
		c.deviceTokenFeeder.next = time.Time{}
		c.deviceTokenFeeder.lastErr = ""
	}
	if c.deviceTokenFeeder.running || now.Before(c.deviceTokenFeeder.next) {
		c.deviceTokenFeeder.mu.Unlock()
		return
	}
	c.deviceTokenFeeder.running = true
	c.deviceTokenFeeder.lastAttempt = now
	c.deviceTokenFeeder.mu.Unlock()

	fctx, cancel := context.WithTimeout(ctx, deviceTokenFeederTimeout)
	tok, err := c.fetchDeviceTokenViaSDK(fctx, o.DeviceTokenNode, sdkDir, o.ClientVersion)
	cancel()
	done := time.Now()

	c.deviceTokenFeeder.mu.Lock()
	c.deviceTokenFeeder.running = false
	defer c.deviceTokenFeeder.mu.Unlock()
	if err != nil {
		c.deviceTokenFeeder.lastErr = truncate(err.Error(), 300)
		c.deviceTokenFeeder.next = done.Add(deviceTokenFeederRetry)
		log.Printf("[device-token] 内置 SDK 供给器失败（%s 后重试）: %v", deviceTokenFeederRetry, err)
		return
	}
	if err := c.SetDeviceToken(tok, deviceTokenFeederPushTTL); err != nil {
		c.deviceTokenFeeder.lastErr = truncate(err.Error(), 300)
		c.deviceTokenFeeder.next = done.Add(deviceTokenFeederRetry)
		return
	}
	c.deviceTokenFeeder.lastSuccess = done
	c.deviceTokenFeeder.lastErr = ""
	c.deviceTokenFeeder.next = done.Add(deviceTokenFeederInterval)
	if !c.deviceTokenFeeder.loggedSuccess {
		log.Printf("[device-token] 内置 SDK 供给器已生成令牌（长度 %d，%s 后刷新）", len(tok), deviceTokenFeederInterval)
		c.deviceTokenFeeder.loggedSuccess = true
	}
}

// TriggerDeviceTokenFeederNow 手动立即执行一次 SDK 获取（面板「立即获取」按钮）。
// 已有一次获取进行中时 tryDeviceTokenFeeder 会直接返回，状态接口照常可读。
func (c *Client) TriggerDeviceTokenFeederNow() error {
	if c == nil {
		return errors.New("device token feeder unavailable")
	}
	o := c.Options()
	if strings.TrimSpace(o.DeviceTokenSDKDir) == "" {
		return errors.New("device_token_sdk_dir 未配置")
	}
	c.deviceTokenFeeder.mu.Lock()
	c.deviceTokenFeeder.next = time.Time{}
	c.deviceTokenFeeder.mu.Unlock()
	go c.tryDeviceTokenFeeder(context.Background())
	return nil
}

func (c *Client) fetchDeviceTokenViaSDK(ctx context.Context, nodeExe, sdkDir, version string) (string, error) {
	sdkDir = strings.TrimSpace(sdkDir)
	if sdkDir == "" {
		return "", errors.New("device_token_sdk_dir 未配置")
	}
	if st, err := os.Stat(sdkDir); err != nil || !st.IsDir() {
		if err != nil {
			return "", fmt.Errorf("SDK 目录不可用: %w", err)
		}
		return "", errors.New("device_token_sdk_dir 不是目录")
	}
	hasShim := fileExists(filepath.Join(sdkDir, "index.cjs"))
	hasNative := fileExists(filepath.Join(sdkDir, "build", "Release", "turing_sdk.node"))
	if !hasShim && !hasNative {
		return "", errors.New("SDK 目录缺少 index.cjs 与 build/Release/turing_sdk.node")
	}
	exe, err := resolveDeviceTokenNode(nodeExe)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(version) == "" {
		version = deviceTokenFeederProductVer
	}

	tmpDir, err := os.MkdirTemp("", "wb2a-dt-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	helper := filepath.Join(tmpDir, "helper.cjs")
	if err := os.WriteFile(helper, []byte(deviceTokenHelperJS), 0o600); err != nil {
		return "", err
	}

	runExe := exe
	scriptArg, sdkArg := helper, sdkDir
	var args []string
	if runtime.GOOS != "windows" && strings.HasSuffix(strings.ToLower(exe), ".exe") {
		wine, werr := findWine()
		if werr != nil {
			return "", werr
		}
		runExe = wine
		args = append(args, exe)
		scriptArg = winePathOf(helper)
		sdkArg = winePathOf(sdkDir)
	}
	args = append(args, scriptArg, sdkArg, strconv.Itoa(deviceTokenFeederChannel), deviceTokenFeederProduct, version)

	outPath := filepath.Join(tmpDir, "stdout.txt")
	errPath := filepath.Join(tmpDir, "stderr.txt")
	outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	errFile, err := os.OpenFile(errPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		outFile.Close()
		return "", err
	}
	cmd := exec.CommandContext(ctx, runExe, args...)
	cmd.Stdout = outFile
	cmd.Stderr = errFile
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = append(os.Environ(),
		"ELECTRON_RUN_AS_NODE=1",
		"NODE_SKIP_PLATFORM_CHECK=1",
	)
	if os.Getenv("WINEPREFIX") == "" {
		cmd.Env = append(cmd.Env, "WINEPREFIX=/tmp/wb2a-wine")
	}
	runErr := cmd.Run()
	outFile.Close()
	errFile.Close()

	out, _ := os.ReadFile(outPath)
	errtxt, _ := os.ReadFile(errPath)
	payload, perr := parseDeviceTokenHelperOutput(out)
	if perr != nil {
		detail := strings.TrimSpace(string(errtxt))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		if detail != "" {
			return "", fmt.Errorf("%v (exit=%v; stderr: %s)", perr, runErr, detail)
		}
		return "", fmt.Errorf("%v (exit=%v)", perr, runErr)
	}
	if !payload.OK || payload.Token == "" {
		if payload.Error != "" {
			return "", fmt.Errorf("SDK 生成失败: %s", payload.Error)
		}
		return "", errors.New("SDK 返回空令牌")
	}
	return payload.Token, nil
}

type deviceTokenHelperPayload struct {
	OK    bool   `json:"ok"`
	Token string `json:"token"`
	Error string `json:"error"`
}

func parseDeviceTokenHelperOutput(out []byte) (deviceTokenHelperPayload, error) {
	var p deviceTokenHelperPayload
	s := strings.TrimSpace(string(out))
	if i := strings.LastIndex(s, "{"); i >= 0 {
		s = s[i:]
	}
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return p, fmt.Errorf("解析 SDK 输出失败: %w", err)
	}
	return p, nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func resolveDeviceTokenNode(nodeExe string) (string, error) {
	nodeExe = strings.TrimSpace(nodeExe)
	if nodeExe == "" {
		nodeExe = "node"
	}
	if strings.ContainsAny(nodeExe, `/\`) || filepath.IsAbs(nodeExe) {
		if _, err := os.Stat(nodeExe); err != nil {
			return "", fmt.Errorf("device_token_node 不可用: %w", err)
		}
		return nodeExe, nil
	}
	p, err := exec.LookPath(nodeExe)
	if err != nil {
		return "", fmt.Errorf("找不到设备令牌运行器 %q（可配置 upstream.device_token_node）: %w", nodeExe, err)
	}
	return p, nil
}

func findWine() (string, error) {
	for _, name := range []string{"wine64", "wine"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range []string{"/usr/lib/wine/wine64", "/usr/bin/wine64"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("找不到 wine64/wine（Linux 运行 Windows SDK 需安装 wine）")
}

func winePathOf(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return "Z:" + strings.ReplaceAll(abs, "/", `\`)
}

// deviceTokenHelperJS 只读加载官方 turing-sdk 并输出一行 JSON（不修改 SDK）。
const deviceTokenHelperJS = `'use strict';
const fs = require('node:fs');
const path = require('node:path');
const args = process.argv.slice(2);
const moduleDir = args[0], channelId = Number(args[1]), productName = args[2], productVersion = args[3];
function finish(payload) { try { process.stdout.write(JSON.stringify(payload)); } catch (e) {} process.exit(0); }
(async () => {
  try {
    const shim = path.join(moduleDir, 'index.cjs');
    const native = path.join(moduleDir, 'build', 'Release', 'turing_sdk.node');
    const binding = fs.existsSync(shim) ? require(shim) : require(native);
    if (typeof binding.isSupported === 'function' && !binding.isSupported()) {
      finish({ ok: false, error: (typeof binding.getLoadError === 'function' && binding.getLoadError()) || 'unsupported' });
      return;
    }
    if (typeof binding.configure !== 'function' || typeof binding.fetchDeviceToken !== 'function') {
      finish({ ok: false, error: 'turing-sdk: configure/fetchDeviceToken missing' });
      return;
    }
    binding.configure(channelId, productName, productVersion);
    const token = await binding.fetchDeviceToken({ usingCachedMessage: true, includesOutdatedMessage: false, includesDeviceInfo: true, timeoutMs: 10000 });
    if (typeof token !== 'string' || token.trim() === '') {
      finish({ ok: false, error: 'empty token' });
      return;
    }
    finish({ ok: true, token: token.trim() });
  } catch (error) {
    finish({ ok: false, error: String((error && (error.message || error)) || error) });
  }
})();
`
