// presence.go 5.13.2 登录会话存在体（对齐官方 SessionPresenceService）。
//
// 官方行为：登录后 500ms 先 /v2/plugin/auth/sessions/report（按 deviceId+deviceName+uid+
// enterpriseId 的 fingerprint 持久化去重，只发一次），随后 /heartbeat 按服务端返回的
// next_heartbeat_seconds（clamp 10–3600s，缺省 30s）调度；失败 30s 起指数退避、封顶
// 300s，404/501 则 30 分钟后再试；refresh 被拒后 stopUntilNextLogin。
//
// 本实现用一个 1s tick 的调度器维护每账号下次执行时刻。device id/name 来自
// data/device-ids/<uid>.json（每账号一个，与登录 /auth/state 的 X-Device-Id 同值）。
package scheduler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/logfmt"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

const (
	presenceDefaultInterval = 30 * time.Second
	presenceMinInterval     = 10 * time.Second
	presenceMaxInterval     = 3600 * time.Second
	presenceMaxBackoff      = 300 * time.Second
	presenceTemporarySkip   = 30 * time.Minute
)

// presenceMarker 是 data/session-presence/<uid>.json 的内容。
type presenceMarker struct {
	Fingerprint string `json:"fingerprint"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	ReportedAt  string `json:"reported_at"`
}

// presenceEntry 是单个账号的调度状态（只在 StartSessionPresence 的 goroutine 内访问）。
type presenceEntry struct {
	next     time.Time
	failures int
}

// presenceFingerprint 与官方 currentFingerprint 同构：deviceId + deviceName + uid +
// enterpriseId。只需在进程内比较并持久化 hash 即可。
func presenceFingerprint(a *auth.Auth, deviceID, deviceName string) string {
	raw := deviceID + "\x1f" + deviceName + "\x1f" + a.UID + "\x1f" + a.EnterpriseID
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func readPresenceFingerprint(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var m presenceMarker
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	return m.Fingerprint
}

func writePresenceMarker(path string, a *auth.Auth, deviceID, deviceName, fp string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(presenceMarker{
		Fingerprint: fp,
		DeviceID:    deviceID,
		DeviceName:  deviceName,
		ReportedAt:  time.Now().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// presenceOnce 执行一个账号的 report（fingerprint 去重）+ heartbeat，返回服务端给的
// next_heartbeat_seconds（0 = 没给，调用方按默认 30s）。
func (s *Scheduler) presenceOnce(a *auth.Auth, dir string) (int, error) {
	if s.cfg.DeviceIDs == nil {
		return 0, fmt.Errorf("device id store not configured")
	}
	dev, err := s.cfg.DeviceIDs.GetOrCreate(a.UID)
	if err != nil {
		return 0, err
	}
	fp := presenceFingerprint(a, dev.DeviceID, dev.DeviceName)
	path := filepath.Join(dir, a.UID+".json")
	if readPresenceFingerprint(path) != fp {
		if err := s.cfg.Upstream.ReportSessionPresenceWithDevice(a, dev.DeviceID, dev.DeviceName); err != nil {
			log.Printf("presence %s: report: %v", logfmt.Label(a.UID, a.NicknameValue()), err)
			return 0, err
		}
		if err := writePresenceMarker(path, a, dev.DeviceID, dev.DeviceName, fp); err != nil {
			log.Printf("presence %s: write marker: %v", logfmt.Label(a.UID, a.NicknameValue()), err)
		}
	}
	sec, err := s.cfg.Upstream.SessionHeartbeat(a)
	if err != nil {
		log.Printf("presence %s: heartbeat: %v", logfmt.Label(a.UID, a.NicknameValue()), err)
		return 0, err
	}
	return sec, nil
}

func presenceInterval(sec int) time.Duration {
	if sec <= 0 {
		return presenceDefaultInterval
	}
	d := time.Duration(sec) * time.Second
	if d < presenceMinInterval {
		return presenceMinInterval
	}
	if d > presenceMaxInterval {
		return presenceMaxInterval
	}
	return d
}

func presenceBackoff(failures int) time.Duration {
	n := failures - 1
	if n < 0 {
		n = 0
	}
	if n > 4 {
		n = 4
	}
	d := presenceDefaultInterval << n
	if d > presenceMaxBackoff {
		d = presenceMaxBackoff
	}
	return d
}

func presenceRetryDelay(err error) time.Duration {
	var ue *upstream.Error
	if errors.As(err, &ue) && (ue.Status == http.StatusNotFound || ue.Status == http.StatusNotImplemented) {
		return presenceTemporarySkip
	}
	return 0
}

// MarkPresenceReported 供登录流程在 login 后立即 report 成功时写 marker，
// 避免调度循环看到无 marker 又重复 report 一次。
func MarkPresenceReported(dir string, a *auth.Auth, deviceID, deviceName string) error {
	return writePresenceMarker(filepath.Join(dir, a.UID+".json"), a, deviceID, deviceName,
		presenceFingerprint(a, deviceID, deviceName))
}

// StartSessionPresence 启动官方同款会话存在调度（ctx 取消即停）。
func (s *Scheduler) StartSessionPresence(ctx context.Context, dir string) {
	go func() {
		entries := map[string]*presenceEntry{}
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		runDue := func() {
			now := time.Now()
			for _, st := range s.cfg.Pool.List() {
				if st.Disabled {
					continue
				}
				a := s.cfg.Pool.AuthByUID(st.UID)
				if a == nil || a.AccessTokenValue() == "" {
					continue
				}
				e := entries[st.UID]
				if e == nil {
					e = &presenceEntry{}
					entries[st.UID] = e
				}
				if now.Before(e.next) {
					continue
				}
				sec, err := s.presenceOnce(a, dir)
				if err != nil {
					if d := presenceRetryDelay(err); d > 0 {
						e.next = now.Add(d)
						continue
					}
					e.failures++
					e.next = now.Add(presenceBackoff(e.failures))
					continue
				}
				e.failures = 0
				e.next = now.Add(presenceInterval(sec))
			}
		}
		runDue()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				runDue()
			}
		}
	}()
}
