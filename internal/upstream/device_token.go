// device_token.go X-Device-Token 外部来源管理与文件兜底。
//
// 支持四层来源（从高到低）：
//  1. 按账号内存推送（PUT /panel/api/accounts/{uid}/device_token）
//  2. upstream.device_token_file 指向目录时的按号文件（<uid>.txt / <uid>）
//  3. 全局内存推送（PUT /panel/api/device_token）
//  4. auth 文件 device_token → config upstream.device_token → 单文件 fallback
//
// 文件热读 5 秒；上限 64 KiB，用于兼容真机 v3 令牌（约 1.2 KiB）与含完整
// 特征块的更长令牌。所有来源都只接受单行可见 ASCII，拒绝控制字符。
package upstream

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

var errDeviceTokenTooLarge = errors.New("device token file too large")
var errDeviceTokenInvalid = errors.New("device token invalid")

const (
	deviceTokenFileTTL    = 5 * time.Second
	deviceTokenFileMaxLen = 64 << 10
	deviceTokenMaxPushTTL = 24 * time.Hour
	deviceTokenStaleAfter = 5 * time.Minute
)

// DeviceTokenStatus 是面板展示用的脱敏设备令牌状态（绝不返回令牌原文）。
type DeviceTokenStatus struct {
	Mode        string                 `json:"mode"` // push_account / file_account / push_global / auth / config / file_global / none
	Source      string                 `json:"source,omitempty"`
	Ready       bool                   `json:"ready"`
	Stale       bool                   `json:"stale"`
	TokenPrefix string                 `json:"token_prefix,omitempty"`
	TokenLen    int                    `json:"token_len,omitempty"`
	UpdatedAt   string                 `json:"updated_at,omitempty"`
	ExpiresAt   string                 `json:"expires_at,omitempty"`
	Auto        *DeviceTokenAutoStatus `json:"auto,omitempty"`
}

type deviceTokenPushEntry struct {
	token     string
	updatedAt time.Time
	expiresAt time.Time
}

func (e deviceTokenPushEntry) active(now time.Time) bool {
	return e.token != "" && (e.expiresAt.IsZero() || now.Before(e.expiresAt))
}

// deviceTokenResolved 是一次解析的完整来源结果。
type deviceTokenResolved struct {
	token     string
	mode      string
	updatedAt time.Time
	expiresAt time.Time
}

func normalizeDeviceToken(token string) (string, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > deviceTokenFileMaxLen {
		return "", errDeviceTokenInvalid
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			return "", errDeviceTokenInvalid
		}
	}
	return token, nil
}

// SetDeviceToken 设置全局内存推送令牌；ttl<=0 表示不设硬过期。
func (c *Client) SetDeviceToken(token string, ttl time.Duration) error {
	tok, err := normalizeDeviceToken(token)
	if err != nil {
		return err
	}
	if ttl < 0 || ttl > deviceTokenMaxPushTTL {
		return errDeviceTokenInvalid
	}
	e := deviceTokenPushEntry{token: tok, updatedAt: time.Now()}
	if ttl > 0 {
		e.expiresAt = e.updatedAt.Add(ttl)
	}
	c.deviceTokenMu.Lock()
	c.deviceTokenPushGlobal = e
	c.deviceTokenMu.Unlock()
	return nil
}

// SetAccountDeviceToken 设置按账号隔离的内存推送令牌；ttl<=0 表示不设硬过期。
func (c *Client) SetAccountDeviceToken(uid, token string, ttl time.Duration) error {
	if strings.TrimSpace(uid) == "" || len(uid) > 128 {
		return errDeviceTokenInvalid
	}
	tok, err := normalizeDeviceToken(token)
	if err != nil {
		return err
	}
	if ttl < 0 || ttl > deviceTokenMaxPushTTL {
		return errDeviceTokenInvalid
	}
	e := deviceTokenPushEntry{token: tok, updatedAt: time.Now()}
	if ttl > 0 {
		e.expiresAt = e.updatedAt.Add(ttl)
	}
	c.deviceTokenMu.Lock()
	if c.deviceTokenPushByUID == nil {
		c.deviceTokenPushByUID = map[string]deviceTokenPushEntry{}
	}
	c.deviceTokenPushByUID[uid] = e
	c.deviceTokenMu.Unlock()
	return nil
}

func (c *Client) ClearDeviceToken() {
	c.deviceTokenMu.Lock()
	c.deviceTokenPushGlobal = deviceTokenPushEntry{}
	c.deviceTokenMu.Unlock()
}

func (c *Client) ClearAccountDeviceToken(uid string) {
	c.deviceTokenMu.Lock()
	delete(c.deviceTokenPushByUID, uid)
	c.deviceTokenMu.Unlock()
}

func (c *Client) ClearAllDeviceTokens() {
	c.deviceTokenMu.Lock()
	c.deviceTokenPushGlobal = deviceTokenPushEntry{}
	c.deviceTokenPushByUID = nil
	c.deviceTokenMu.Unlock()
}

// RefreshDeviceTokenCache 清空文件热读缓存（面板「立即检查」用）。
func (c *Client) RefreshDeviceTokenCache() { clearDeviceTokenFileCache() }

func (c *Client) deviceTokenPushFor(uid string) (deviceTokenPushEntry, bool) {
	c.deviceTokenMu.RLock()
	defer c.deviceTokenMu.RUnlock()
	now := time.Now()
	if uid != "" {
		if e, ok := c.deviceTokenPushByUID[uid]; ok && e.active(now) {
			return e, true
		}
	}
	if e := c.deviceTokenPushGlobal; e.active(now) {
		return e, true
	}
	return deviceTokenPushEntry{}, false
}

// resolvedDeviceTokenFor 按优先级解析账号（a 可为 nil，用于登录发起阶段）。
func (c *Client) resolvedDeviceTokenFor(a *auth.Auth) deviceTokenResolved {
	uid := ""
	if a != nil {
		uid = a.UID
	}
	now := time.Now()
	if uid != "" {
		c.deviceTokenMu.RLock()
		e, ok := c.deviceTokenPushByUID[uid]
		c.deviceTokenMu.RUnlock()
		if ok && e.active(now) {
			return deviceTokenResolved{token: e.token, mode: "push_account", updatedAt: e.updatedAt, expiresAt: e.expiresAt}
		}
	}
	opts := c.Options()
	if opts.DeviceTokenFile != "" && deviceTokenPathIsDir(opts.DeviceTokenFile) {
		tok := readDeviceTokenFileFor(opts.DeviceTokenFile, uid)
		if tok != "" {
			return deviceTokenResolved{token: tok, mode: "file_account"}
		}
		if uid != "" {
			// 按号目录模式：已知 uid 缺号严格不回退到其他账号/全局来源。
			return deviceTokenResolved{}
		}
		// 登录发起阶段 uid 未知，default.txt 是可选项，缺失允许继续走全局来源。
	}
	c.deviceTokenMu.RLock()
	e := c.deviceTokenPushGlobal
	c.deviceTokenMu.RUnlock()
	if e.active(now) {
		return deviceTokenResolved{token: e.token, mode: "push_global", updatedAt: e.updatedAt, expiresAt: e.expiresAt}
	}
	if a != nil && strings.TrimSpace(a.DeviceToken) != "" {
		if tok, err := normalizeDeviceToken(a.DeviceToken); err == nil {
			return deviceTokenResolved{token: tok, mode: "auth"}
		}
	}
	if strings.TrimSpace(opts.DeviceToken) != "" {
		if tok, err := normalizeDeviceToken(opts.DeviceToken); err == nil {
			return deviceTokenResolved{token: tok, mode: "config"}
		}
	}
	if opts.DeviceTokenFile != "" && !deviceTokenPathIsDir(opts.DeviceTokenFile) {
		if tok := readDeviceTokenFileFor(opts.DeviceTokenFile, ""); tok != "" {
			return deviceTokenResolved{token: tok, mode: "file_global"}
		}
	}
	return deviceTokenResolved{}
}

// resolveDeviceToken 保留原调用点签名。
func (c *Client) resolveDeviceToken(a *auth.Auth) string {
	return c.resolvedDeviceTokenFor(a).token
}

// LoginDeviceToken 登录（auth/state）尚未拿到 uid 时的外部设备令牌：按号目录的
// default.txt 优先，其次全局推送、配置和单文件。
func (c *Client) LoginDeviceToken() string {
	return c.resolvedDeviceTokenFor(nil).token
}

func (c *Client) DeviceTokenStatus() DeviceTokenStatus {
	return c.deviceTokenStatusFor(nil)
}

func (c *Client) AccountDeviceTokenStatus(a *auth.Auth) DeviceTokenStatus {
	return c.deviceTokenStatusFor(a)
}

func (c *Client) deviceTokenStatusFor(a *auth.Auth) DeviceTokenStatus {
	r := c.resolvedDeviceTokenFor(a)
	st := DeviceTokenStatus{Mode: "none", Auto: c.deviceTokenAutoStatus()}
	if r.token == "" {
		return st
	}
	st.Mode = r.mode
	st.Ready = true
	st.TokenLen = len(r.token)
	st.TokenPrefix = deviceTokenPrefix(r.token)
	switch r.mode {
	case "push_account", "push_global":
		st.Source = "push"
	case "file_account", "file_global":
		st.Source = "file"
	case "auth":
		st.Source = "auth"
	case "config":
		st.Source = "config"
	}
	if !r.updatedAt.IsZero() {
		st.UpdatedAt = r.updatedAt.Format(time.RFC3339)
		st.Stale = time.Since(r.updatedAt) > deviceTokenStaleAfter
	}
	if !r.expiresAt.IsZero() {
		st.ExpiresAt = r.expiresAt.Format(time.RFC3339)
	}
	return st
}

func deviceTokenPrefix(token string) string {
	if len(token) <= 4 {
		return "…"
	}
	if len(token) <= 12 {
		return token[:4] + "…"
	}
	return token[:8] + "…" + token[len(token)-4:]
}

// ---------- 文件热读缓存 ----------

type deviceTokenFileCacheEntry struct {
	token  string
	readAt time.Time
}

var deviceTokenFileCaches = struct {
	mu sync.Mutex
	m  map[string]deviceTokenFileCacheEntry
}{m: map[string]deviceTokenFileCacheEntry{}}

func clearDeviceTokenFileCache() {
	deviceTokenFileCaches.mu.Lock()
	deviceTokenFileCaches.m = map[string]deviceTokenFileCacheEntry{}
	deviceTokenFileCaches.mu.Unlock()
}

func deviceTokenPathIsDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// readDeviceTokenFileFor 读取单文件或按号目录中的令牌；uid 空时目录取 default.txt。
func readDeviceTokenFileFor(path, uid string) string {
	if path == "" {
		return ""
	}
	file := path
	if deviceTokenPathIsDir(path) {
		if uid == "" {
			file = filepath.Join(path, "default.txt")
		} else {
			cand := filepath.Join(path, uid+".txt")
			if _, err := os.Stat(cand); err == nil {
				file = cand
			} else if _, err := os.Stat(filepath.Join(path, uid)); err == nil {
				file = filepath.Join(path, uid)
			} else {
				return ""
			}
		}
	}
	deviceTokenFileCaches.mu.Lock()
	defer deviceTokenFileCaches.mu.Unlock()
	if e, ok := deviceTokenFileCaches.m[file]; ok && time.Since(e.readAt) < deviceTokenFileTTL {
		return e.token
	}
	tok, err := readTrimmedFile(file, deviceTokenFileMaxLen)
	if err != nil {
		deviceTokenFileCaches.m[file] = deviceTokenFileCacheEntry{readAt: time.Now()}
		return ""
	}
	if _, err := normalizeDeviceToken(tok); err != nil {
		deviceTokenFileCaches.m[file] = deviceTokenFileCacheEntry{readAt: time.Now()}
		return ""
	}
	deviceTokenFileCaches.m[file] = deviceTokenFileCacheEntry{token: tok, readAt: time.Now()}
	return tok
}

// readTrimmedFile 读文件并 trim 首尾空白，超过 maxLen 返回错误。
func readTrimmedFile(path string, maxLen int) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.Size() > int64(maxLen) {
		return "", errDeviceTokenTooLarge
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}
