// presence.go 5.13.2 登录会话存在体：对池内可用账号定时发送登录会话心跳。
//
// 官方 SessionPresenceService 登录后立即 report + heartbeat，之后按服务端返回的
// next_heartbeat_seconds（实测 3600）周期心跳。网关的 independent 定时循环从
// 启动时跑一轮，之后每小时跑一轮；禁用号跳过。
package scheduler

import (
	"context"
	"log"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/logfmt"
)

// sessionPresenceInterval 官方实测心跳间隔（next_heartbeat_seconds=3600）。
const sessionPresenceInterval = time.Hour

// RunSessionPresenceNow 对所有可用账号执行一次登录会话上报 + 心跳。
func (s *Scheduler) RunSessionPresenceNow() {
	for _, st := range s.cfg.Pool.List() {
		if st.Disabled {
			continue
		}
		a := s.cfg.Pool.AuthByUID(st.UID)
		if a == nil || a.AccessTokenValue() == "" {
			continue
		}
		if err := s.cfg.Upstream.ReportSessionPresence(a); err != nil {
			log.Printf("presence %s: report: %v", logfmt.Label(st.UID, st.Nickname), err)
		}
		if _, err := s.cfg.Upstream.SessionHeartbeat(a); err != nil {
			log.Printf("presence %s: heartbeat: %v", logfmt.Label(st.UID, st.Nickname), err)
		}
	}
}

// StartSessionPresence 启动登录会话心跳后台循环（ctx 取消即停）。
func (s *Scheduler) StartSessionPresence(ctx context.Context) {
	go func() {
		s.RunSessionPresenceNow()
		t := time.NewTicker(sessionPresenceInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.RunSessionPresenceNow()
			}
		}
	}()
}
