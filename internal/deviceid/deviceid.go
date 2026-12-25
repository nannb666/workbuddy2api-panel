// Package deviceid 持久化网关自己的设备身份（data/device-id）。
//
// 对齐官方 5.13.2 的 getStableDeviceId()/getFriendlyDeviceName()：同一台机器
// 所有账号、登录 /auth/state 与 sessions/report 共用同一个 device_id。
// 文件内容：{"device_id":"<uuid>","device_name":"workbuddy2api"}。
package deviceid

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Identity 是 data/device-id 文件的内容。
type Identity struct {
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// DefaultDeviceName 默认设备名。官方取自主机名，但 Docker 的 hostname 每次
// 重建都会变（容器 ID），那会让 fingerprint 跟着变、每次重启都重报 report。
const DefaultDeviceName = "workbuddy2api"

// LoadOrCreate 读取 path；文件不存在时生成稳定 UUID 并原子写入。
// device_id 必须是官方 X-Device-Id 可接受的形态（8-64 位小写字母/数字/连字符）。
func LoadOrCreate(path string) (*Identity, error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		var v Identity
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("parse device id %s: %w", path, err)
		}
		if !validDeviceID(v.DeviceID) {
			return nil, fmt.Errorf("invalid device_id in %s", path)
		}
		if v.DeviceName == "" {
			v.DeviceName = DefaultDeviceName
		}
		return &v, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read device id: %w", err)
	}
	id, err := newUUID()
	if err != nil {
		return nil, fmt.Errorf("generate device id: %w", err)
	}
	v := &Identity{DeviceID: id, DeviceName: DefaultDeviceName}
	out, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, err
	}
	return v, nil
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
