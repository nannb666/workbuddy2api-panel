// device_token_feeder.go 内置 X-Device-Token 供给器：
// 在显式开启并配置 SDK 目录时，定时拉起官方 WorkBuddy 桌面端自带的 turing-sdk
// （Windows 原生或 Linux Wine），取一枚 v3 令牌写进进程内存的全局推送槽位。
// SDK/Node 不打包进镜像，由用户挂载；仅配置目录、未开启开关时不会启动取票。
package upstream

import (
	"bytes"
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
	// Enabled 是供给器实际运行状态：总开关开启且 SDK 目录非空。
	Enabled bool `json:"enabled"`
	// Configured 表示配置了 SDK 目录，不代表已经启用。
	Configured      bool   `json:"configured"`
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
	enabledSeen   bool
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
	sdkDir := strings.TrimSpace(o.DeviceTokenSDKDir)
	c.deviceTokenFeeder.mu.Lock()
	defer c.deviceTokenFeeder.mu.Unlock()
	if sdkDir == "" && c.deviceTokenFeeder.lastAttempt.IsZero() {
		return nil
	}
	return &DeviceTokenAutoStatus{
		Enabled:         o.DeviceTokenSDKEnabled && sdkDir != "",
		Configured:      sdkDir != "",
		SDKDir:          sdkDir,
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

// RunDeviceTokenFeeder 后台循环；是否真正取票由开关 + SDK 目录决定，支持热切换。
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
	enabled := o.DeviceTokenSDKEnabled && sdkDir != ""
	now := time.Now()
	c.deviceTokenFeeder.mu.Lock()
	if c.deviceTokenFeeder.sdkDirSeen != sdkDir || c.deviceTokenFeeder.enabledSeen != enabled {
		c.deviceTokenFeeder.sdkDirSeen = sdkDir
		c.deviceTokenFeeder.enabledSeen = enabled
		c.deviceTokenFeeder.next = time.Time{}
		c.deviceTokenFeeder.lastErr = ""
	}
	if !enabled || c.deviceTokenFeeder.running || now.Before(c.deviceTokenFeeder.next) {
		c.deviceTokenFeeder.mu.Unlock()
		return
	}
	prevErr := c.deviceTokenFeeder.lastErr
	c.deviceTokenFeeder.running = true
	c.deviceTokenFeeder.lastAttempt = now
	// 先按失败周期占位，成功后改为 4 分钟刷新，避免并发 tick 重复拉起子进程。
	c.deviceTokenFeeder.next = now.Add(deviceTokenFeederRetry)
	c.deviceTokenFeeder.mu.Unlock()

	fctx, cancel := context.WithTimeout(ctx, deviceTokenFeederTimeout)
	tok, err := c.fetchDeviceTokenViaSDK(fctx, o.DeviceTokenNode, sdkDir, o.ClientVersion)
	cancel()
	done := time.Now()

	c.deviceTokenFeeder.mu.Lock()
	defer c.deviceTokenFeeder.mu.Unlock()
	c.deviceTokenFeeder.running = false
	if ctx.Err() != nil {
		// 进程退出中，不记失败，也不把下一次安排到很久以后。
		return
	}
	recordErr := func(msg string) {
		c.deviceTokenFeeder.lastErr = msg
		c.deviceTokenFeeder.next = done.Add(deviceTokenFeederRetry)
		if msg != prevErr {
			log.Printf("[device-token] 内置 SDK 供给器失败（%s 后重试）: %s", deviceTokenFeederRetry, msg)
		}
	}
	if err != nil {
		recordErr(conciseText(err.Error(), 300))
		return
	}
	if err := c.SetDeviceToken(tok, deviceTokenFeederPushTTL); err != nil {
		recordErr(conciseText(err.Error(), 300))
		return
	}
	c.deviceTokenFeeder.lastSuccess = done
	c.deviceTokenFeeder.lastErr = ""
	c.deviceTokenFeeder.next = done.Add(deviceTokenFeederInterval)
	if !c.deviceTokenFeeder.loggedSuccess || prevErr != "" {
		log.Printf("[device-token] 内置 SDK 供给器已生成令牌（长度 %d，%s 后刷新）", len(tok), deviceTokenFeederInterval)
		c.deviceTokenFeeder.loggedSuccess = true
	}
}

// TriggerDeviceTokenFeederNow 手动立即执行一次 SDK 获取（面板「立即获取」按钮）。
// 总开关关闭、目录为空或已有获取进行中时不会启动；状态接口照常可读。
func (c *Client) TriggerDeviceTokenFeederNow() error {
	if c == nil {
		return errors.New("device token feeder unavailable")
	}
	o := c.Options()
	if !o.DeviceTokenSDKEnabled {
		return errors.New("device_token_sdk_enabled 未开启，SDK 供给器不会取票")
	}
	if strings.TrimSpace(o.DeviceTokenSDKDir) == "" {
		return errors.New("device_token_sdk_dir 未配置")
	}
	c.deviceTokenFeeder.mu.Lock()
	c.deviceTokenFeeder.next = time.Time{}
	c.deviceTokenFeeder.mu.Unlock()
	go c.tryDeviceTokenFeeder(context.Background())
	return nil
}

// checkDomesticSDKVariant 启动子进程前检查 SDK 区域标记（根目录与 build/Release）。
// 旧版没有标记文件时保持兼容；只要存在标记，就必须是合法且唯一的 domestic。
func checkDomesticSDKVariant(dir string) error {
	const name = "turing-sdk-variant.json"
	for _, rel := range []string{name, filepath.Join("build", "Release", name)} {
		path := filepath.Join(dir, rel)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("无法检查 SDK 区域标记 %s", rel)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("无法读取 SDK 区域标记 %s", rel)
		}
		if !validDomesticMarker(data) {
			return fmt.Errorf("SDK 区域标记 %s 无效或不属于国内版", rel)
		}
	}
	return nil
}

// validDomesticMarker 严格校验 JSON，避免重复字段或尾随数据掩盖真实区域声明。
func validDomesticMarker(data []byte) bool {
	if !json.Valid(data) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return false
	}
	found := false
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return false
		}
		if key != "variant" {
			var skip json.RawMessage
			if dec.Decode(&skip) != nil {
				return false
			}
			continue
		}
		var variant string
		if found || dec.Decode(&variant) != nil || variant != "domestic" {
			return false
		}
		found = true
	}
	return found
}

func (c *Client) fetchDeviceTokenViaSDK(ctx context.Context, nodeExe, sdkDir, version string) (string, error) {
	sdkDir = strings.TrimSpace(sdkDir)
	if sdkDir == "" {
		return "", errors.New("device_token_sdk_dir 未配置")
	}
	info, err := os.Stat(sdkDir)
	if err != nil {
		return "", errors.New("SDK 目录不可用，请检查目录是否存在及读取权限")
	}
	if !info.IsDir() {
		return "", errors.New("device_token_sdk_dir 不是目录")
	}
	if err := checkDomesticSDKVariant(sdkDir); err != nil {
		return "", err
	}
	has := func(rel ...string) bool {
		_, err := os.Stat(filepath.Join(append([]string{sdkDir}, rel...)...))
		return err == nil
	}
	if !has("index.cjs") && !has("build", "Release", "turing_sdk.node") {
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
		return "", fmt.Errorf("创建临时目录失败: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	helper := filepath.Join(tmpDir, "helper.cjs")
	if err := os.WriteFile(helper, []byte(deviceTokenHelperJS), 0o600); err != nil {
		return "", fmt.Errorf("写辅助脚本失败: %w", err)
	}

	runExe := exe
	scriptArg, sdkArg, nativeDir := helper, sdkDir, sdkDir
	var args []string
	// 非 Windows 上指向 .exe（Windows 版 node.exe / WorkBuddy-app.exe）时自动走 Wine；
	// 传给 Windows 程序的路径必须转成 Z:\ 形式。
	if runtime.GOOS != "windows" && strings.HasSuffix(strings.ToLower(exe), ".exe") {
		wine, err := findWine()
		if err != nil {
			return "", err
		}
		absSDK, err := filepath.Abs(sdkDir)
		if err != nil {
			return "", fmt.Errorf("解析 SDK 目录绝对路径失败: %w", err)
		}
		runExe = wine
		args = append(args, exe)
		scriptArg, sdkArg = winePathOf(helper), winePathOf(absSDK)
		nativeDir = sdkArg
	}
	args = append(args, scriptArg, sdkArg,
		strconv.Itoa(deviceTokenFeederChannel), deviceTokenFeederProduct, version)

	isWinBinary := runtime.GOOS == "windows" || (runtime.GOOS != "windows" && strings.HasSuffix(strings.ToLower(exe), ".exe"))
	underWine := runtime.GOOS != "windows" && isWinBinary
	// 官方 SDK 的异步完成回调挂在宿主消息队列上：macOS 要推 CFRunLoop，
	// Windows 要推 Win32 消息循环。按需编译极小的 N-API 泵；没有编译器则直连 SDK。
	pump := compileDeviceTokenPump(tmpDir, isWinBinary)
	tokenOutPath := filepath.Join(tmpDir, "token.json")
	timeoutMs := 15000
	if deadline, ok := ctx.Deadline(); ok {
		if ms := int(time.Until(deadline) / time.Millisecond); ms >= 2000 {
			timeoutMs = ms
		}
	}

	// stdout/stderr 落到文件而不是管道：wineserver 可能继承管道写端导致 Wait 永久卡死。
	outPath := filepath.Join(tmpDir, "stdout.txt")
	errPath := filepath.Join(tmpDir, "stderr.txt")
	outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("创建输出文件失败: %w", err)
	}
	errFile, err := os.OpenFile(errPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		outFile.Close()
		return "", fmt.Errorf("创建错误输出文件失败: %w", err)
	}

	// Wine 下 CRT 析构可能在令牌写出后异常退出；令牌文件一旦落地就 harvest 并结束子进程。
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopPoll := make(chan struct{})
	defer close(stopPoll)
	go func() {
		t := time.NewTicker(80 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopPoll:
				return
			case <-t.C:
				data, err := os.ReadFile(tokenOutPath)
				if err != nil {
					continue
				}
				if p, err := parseDeviceTokenHelperOutput(data); err == nil && p.OK && p.Token != "" {
					cancel()
					return
				}
			}
		}
	}()

	cmd := exec.CommandContext(runCtx, runExe, args...)
	cmd.Stdout = outFile
	cmd.Stderr = errFile
	cmd.Stdin = nil
	cmd.WaitDelay = 3 * time.Second
	cmd.SysProcAttr = deviceTokenSysProcAttr()
	baseEnv := os.Environ()
	if runtime.GOOS == "windows" && !underWine {
		baseEnv = deviceTokenMinimalWindowsEnv()
	}
	cmd.Env = append(baseEnv,
		"ELECTRON_RUN_AS_NODE=1",
		"ELECTRON_NO_ATTACH_CONSOLE=1",
		"NODE_SKIP_PLATFORM_CHECK=1",
		"WB_TURING_NATIVE_DIR="+nativeDir,
		"TURING_OUT_FILE="+deviceTokenGuestPath(tokenOutPath, underWine),
		"TURING_TIMEOUT_MS="+strconv.Itoa(timeoutMs),
		"TURING_KEYCHAIN_STORAGE=0",
		"TURING_CHANNEL_ID="+strconv.Itoa(deviceTokenFeederChannel),
		"TURING_PRODUCT_NAME="+deviceTokenFeederProduct,
		"TURING_PRODUCT_VERSION="+version,
	)
	if underWine && os.Getenv("WINEPREFIX") == "" {
		cmd.Env = append(cmd.Env, "WINEPREFIX=/tmp/wb2a-wine")
	}
	if pump != "" {
		cmd.Env = append(cmd.Env, "TURING_PUMP_PATH="+deviceTokenGuestPath(pump, underWine))
	}
	runErr := cmd.Run()
	outFile.Close()
	errFile.Close()

	stdout, _ := os.ReadFile(outPath)
	stderr, _ := os.ReadFile(errPath)
	payload, parseErr := parseDeviceTokenHelperOutput(stdout)
	if data, err := os.ReadFile(tokenOutPath); err == nil {
		if p, err := parseDeviceTokenHelperOutput(data); err == nil && p.OK && p.Token != "" {
			payload, parseErr = p, nil
		}
	}
	if parseErr != nil {
		if detail := conciseText(string(stderr), 300); detail != "" {
			return "", fmt.Errorf("%v (exit=%v; stderr: %s)", parseErr, runErr, detail)
		}
		return "", fmt.Errorf("%v (exit=%v)", parseErr, runErr)
	}
	if !payload.OK {
		msg := payload.Error
		if msg == "" {
			msg = "unknown"
		}
		return "", fmt.Errorf("Turing SDK 报错: %s", conciseText(msg, 200))
	}
	tok, err := normalizeDeviceToken(payload.Token)
	if err != nil {
		return "", fmt.Errorf("Turing SDK 返回非法令牌: %w", err)
	}
	return tok, nil
}

type deviceTokenHelperPayload struct {
	OK    bool   `json:"ok"`
	Token string `json:"token"`
	Error string `json:"error"`
}

// parseDeviceTokenHelperOutput 从辅助脚本 stdout 里取最后一行 JSON（容忍前导日志）。
func parseDeviceTokenHelperOutput(out []byte) (deviceTokenHelperPayload, error) {
	var payload deviceTokenHelperPayload
	lines := strings.Split(string(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(strings.TrimRight(lines[i], "\r"))
		if !strings.HasPrefix(line, "{") {
			continue
		}
		if err := json.Unmarshal([]byte(line), &payload); err != nil {
			return payload, fmt.Errorf("辅助脚本输出不是合法 JSON: %w", err)
		}
		return payload, nil
	}
	return payload, errors.New("辅助脚本没有输出令牌 JSON")
}

// resolveDeviceTokenNode 解析 node / Electron 可执行文件路径。
func resolveDeviceTokenNode(nodeExe string) (string, error) {
	nodeExe = strings.TrimSpace(nodeExe)
	if nodeExe == "" {
		nodeExe = "node"
	}
	if strings.ContainsAny(nodeExe, `/\`) || filepath.IsAbs(nodeExe) {
		info, err := os.Stat(nodeExe)
		if err != nil {
			return "", fmt.Errorf("device_token_node 不可用: %w", err)
		}
		if info.IsDir() {
			return "", errors.New("device_token_node 是目录")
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

// winePathOf 把 Unix 绝对路径转成 Wine 的 Z:\ 盘路径。
func winePathOf(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return "Z:" + strings.ReplaceAll(abs, "/", `\`)
}

// conciseText 压成单行并截断，避免把多行 stderr / 过长错误整段打进日志或 API。
func conciseText(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max] + "…"
	}
	return s
}

// deviceTokenHelperJS 内嵌辅助脚本（只读加载官方 SDK，输出一行 JSON）。
// 参数：<sdkDir> <channelId> <productName> <productVersion>。
// 兼容两种客户端布局：带 index.cjs 的垫片目录，以及只有 build/Release/turing_sdk.node
// 的国内客户端。
const deviceTokenHelperJS = `'use strict';
const fs = require('node:fs');
const path = require('node:path');
const [, , moduleDir, channelId, productName, productVersion] = process.argv;
const outFile = (process.env.TURING_OUT_FILE || '').trim();
const pumpPath = (process.env.TURING_PUMP_PATH || '').trim();
const timeoutMs = Math.max(2000, Number.parseInt(process.env.TURING_TIMEOUT_MS || '', 10) || 15000);
let done = false;

function finish(payload) {
  if (done) return;
  done = true;
  const line = JSON.stringify(payload);
  if (outFile) {
    try {
      const tmp = outFile + '.tmp';
      fs.writeFileSync(tmp, line, { encoding: 'utf8', mode: 0o600 });
      fs.renameSync(tmp, outFile);
    } catch {}
  }
  try { process.stdout.write(line); } catch {}
  process.exit(0);
}

const watchdog = setTimeout(() => {
  finish({ ok: false, error: 'timeout' });
}, timeoutMs);
if (typeof watchdog.unref === 'function') watchdog.unref();

function loadBinding() {
  const shim = path.join(moduleDir, 'index.cjs');
  if (fs.existsSync(shim)) return require(shim);
  const native = path.join(moduleDir, 'build', 'Release', 'turing_sdk.node');
  if (fs.existsSync(native)) return require(native);
  throw new Error('turing-sdk: index.cjs and build/Release/turing_sdk.node both missing');
}

(async () => {
  try {
    const binding = loadBinding();
    if (typeof binding.isSupported === 'function' && !binding.isSupported()) {
      finish({ ok: false, error: (typeof binding.getLoadError === 'function' && binding.getLoadError()) || 'unsupported' });
      return;
    }
    if (typeof binding.configure !== 'function' || typeof binding.fetchDeviceToken !== 'function') {
      finish({ ok: false, error: 'turing-sdk: configure/fetchDeviceToken missing' });
      return;
    }
    // 第四个参数关掉 SDK 的系统钥匙串写入，避免代理进程改动桌面端凭据。
    binding.configure(Number(channelId), productName, productVersion, false);
    let request = Promise.resolve().then(() => binding.fetchDeviceToken({
      usingCachedMessage: true,
      includesOutdatedMessage: true,
      includesDeviceInfo: true,
      timeoutMs: Math.max(1000, timeoutMs - 2000),
    }));
    // 官方 SDK 的异步完成回调挂在宿主 UI 循环上，libuv 不会自动推动它。
    if (pumpPath) {
      let pump = null;
      try { pump = require(pumpPath).pump; } catch {}
      if (typeof pump === 'function') {
        const timer = setInterval(() => { try { pump(); } catch {} }, 15);
        if (typeof timer.unref === 'function') timer.unref();
        request = request.finally(() => clearInterval(timer));
      }
    }
    const token = await request;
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
