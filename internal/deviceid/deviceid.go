// Package deviceid 持久化每账号的网关设备身份（data/device-ids/<uid>.json）。
//
// 每个账号一个 device_id：登录 /auth/state 时先生成一个候选，登录成功即绑定到该
// uid 并落盘；之后 sessions/report 与再次登录都用同一个值。文件内容：
// {"device_id":"<uuid>","device_name":"workbuddy2api"}。
package deviceid

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Identity 是 data/device-ids/<uid>.json 的内容。
type Identity struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// DefaultDeviceName 默认设备名。官方取自主机名，但 Docker 的 hostname 每次
// 重建都会变（容器 ID），那会让 fingerprint 跟着变。
const DefaultDeviceName = "workbuddy2api"

// Store 管理 data/device-ids 目录下的每账号设备身份。
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore 以目录构建 Store（目录按需创建）。
func NewStore(dir string) *Store { return &Store{dir: dir} }

// Dir 返回存储目录。
func (s *Store) Dir() string { return s.dir }

func validUID(uid string) bool {
	if uid == "" || len(uid) > 64 {
		return false
	}
	for _, c := range uid {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *Store) path(uid string) (string, error) {
	if !validUID(uid) {
		return "", fmt.Errorf("invalid uid for device id: %q", uid)
	}
	return filepath.Join(s.dir, uid+".json"), nil
}

// Get 读取账号的设备身份；文件不存在返回 (nil, nil)。
func (s *Store) Get(uid string) (*Identity, error) {
	p, err := s.path(uid)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v Identity
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("parse device id %s: %w", p, err)
	}
	if !validDeviceID(v.DeviceID) {
		return nil, fmt.Errorf("invalid device_id in %s", p)
	}
	if v.DeviceName == "" {
		v.DeviceName = DefaultDeviceName
	}
	return &v, nil
}

// GetOrCreate 读取账号设备身份；不存在就生成并持久化。
func (s *Store) GetOrCreate(uid string) (*Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.Get(uid)
	if err != nil || v != nil {
		return v, err
	}
	v, err = NewIdentity()
	if err != nil {
		return nil, err
	}
	if err := s.setLocked(uid, v); err != nil {
		return nil, err
	}
	return v, nil
}

// Set 覆盖写账号设备身份（登录成功时把 /auth/state 用的候选值绑定给 uid）。
func (s *Store) Set(uid string, v *Identity) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setLocked(uid, v)
}

func (s *Store) setLocked(uid string, v *Identity) error {
	if v == nil || !validDeviceID(v.DeviceID) {
		return fmt.Errorf("invalid device identity for uid %q", uid)
	}
	if v.DeviceName == "" {
		v.DeviceName = DefaultDeviceName
	}
	p, err := s.path(uid)
	if err != nil {
		return err
	}
	out, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Remove 删除账号设备身份文件（账号被删除时调用）。
func (s *Store) Remove(uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.path(uid)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// NewIdentity 生成新的随机设备身份（登录 /auth/state 之前调用）。
func NewIdentity() (*Identity, error) {
	id, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("generate device id: %w", err)
	}
	return &Identity{DeviceID: id, DeviceName: DefaultDeviceName}, nil
}

func validDeviceID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// newUUID 生成 v4 UUID（36 字符小写带横杠，符合官方 device-id 校验）。
func newUUID() (string, error) {
	b := make([]byte, 16)
	if _, err := cryptorand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b)
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32], nil
}
