// xiaohuanxiong_runtime.go 小浣熊第二 provider 的装配：独立 auth/state/pool/server/scheduler。
package main

import (
	"log"
	"os"
	"time"

	xhxauth "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
	xhxpool "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/pool"
	xhxreqlog "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/reqlog"
	xhxscheduler "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/scheduler"
	xhxserver "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/server"
	xhxsession "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/session"
	xhxupstream "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/upstream"
	xhxusage "github.com/linguo2625469/workbuddy2api-panel/internal/xhx/usage"
)

type xhxRuntime struct {
	pool      *xhxpool.Pool
	upstream  *xhxupstream.Client
	handler   *xhxserver.Handler
	scheduler *xhxscheduler.Scheduler
	session   *xhxsession.Router
	usage     *xhxusage.Recorder
	reqlog    *xhxreqlog.Recorder
}

func newXHXRuntime(cfg *Config) (*xhxRuntime, error) {
	x := cfg.Xiaohuanxiong
	if !x.Enabled {
		return nil, nil
	}
	if err := os.MkdirAll(x.AuthDir, 0o700); err != nil {
		return nil, err
	}
	auths, err := xhxauth.LoadDir(x.AuthDir)
	if err != nil {
		return nil, err
	}
	p := xhxpool.New(x.StateFile)
	p.ApplyLimits(xhxLimitsOf(cfg))
	p.SyncToDir(auths)
	log.Printf("[xhx] loaded %d account(s) from %s", len(auths), x.AuthDir)

	up := xhxupstream.New()
	applyXHXUpstream(up, cfg)

	usagePath := stateSibling(x.StateFile, "xhx-usage.json")
	rec := xhxusage.New(usagePath)
	rec.Start()
	rlog := xhxreqlog.New(xhxreqlog.Config{Dir: stateSibling(x.StateFile, "xhx-requests"), Enabled: cfg.Logging.RequestArchiveEnabled, RetentionDays: cfg.Logging.RequestRetentionDays, MaxBytes: int64(cfg.Logging.RequestArchiveMaxMB) << 20})

	sess := xhxsession.New(xhxsession.Config{
		Enabled:    cfg.SessionSticky.Enabled,
		TTL:        cfg.SessionTTL,
		GCInterval: cfg.SessionGCInterval,
	})
	sch := xhxscheduler.New(xhxscheduler.Config{
		Pool:                   p,
		Upstream:               up,
		CheckinHours:           cfg.Schedule.CheckinHours,
		KeepaliveHours:         cfg.Schedule.KeepaliveHours,
		CheckinEnabled:         cfg.Schedule.CheckinEnabled,
		KeepaliveEnabled:       cfg.Schedule.KeepaliveEnabled,
		BalanceRefreshInterval: cfg.BalanceRefreshInterval,
	})
	h := xhxserver.NewHandler(xhxserver.Config{
		Pool:                  p,
		Upstream:              up,
		APIKey:                cfg.APIKey,
		DefaultModel:          x.DefaultModel,
		PromptMode:            cfg.Prompt.Mode,
		PromptText:            cfg.PromptText,
		IncludeUpstreamHidden: true,
		StripSN:               cfg.Models.XHXStripSN,
		Session:               sess,
		Usage:                 rec,
		RequestLog:            rlog,
		RequestClientInfo:     cfg.Logging.RequestClientInfo,
	})
	return &xhxRuntime{pool: p, upstream: up, handler: h, scheduler: sch, session: sess, usage: rec, reqlog: rlog}, nil
}

func xhxLimitsOf(cfg *Config) xhxpool.Limits {
	l := xhxpool.DefaultLimits()
	if cfg.Pool.BreakerThreshold > 0 {
		l.BreakerThreshold = cfg.Pool.BreakerThreshold
	}
	if cfg.BreakerCooldownDur > 0 {
		l.BreakerCooldown = cfg.BreakerCooldownDur
	}
	if cfg.BreakerCooldownMaxD > 0 {
		l.BreakerCooldownMax = cfg.BreakerCooldownMaxD
	}
	if cfg.Pool.DegradeThreshold > 0 {
		l.DegradeThreshold = cfg.Pool.DegradeThreshold
	}
	if cfg.DegradeCooldownDur > 0 {
		l.DegradeCooldown = cfg.DegradeCooldownDur
	}
	if cfg.DegradeCooldownMaxD > 0 {
		l.DegradeCooldownMax = cfg.DegradeCooldownMaxD
	}
	if cfg.Pool.IdleWeightPerHour > 0 {
		l.IdleWeightPerHour = cfg.Pool.IdleWeightPerHour
	}
	if cfg.Pool.IdleWeightMax > 0 {
		l.IdleWeightMax = cfg.Pool.IdleWeightMax
	}
	if cfg.ExpiringSoonDur > 0 {
		l.ExpiringSoon = cfg.ExpiringSoonDur
	}
	if cfg.SoftRateDur > 0 {
		l.SoftCooldown = cfg.SoftRateDur
	}
	if cfg.SoftRateMaxDur > 0 {
		l.SoftCooldownMax = cfg.SoftRateMaxDur
	}
	return l
}

func applyXHXUpstream(up *xhxupstream.Client, cfg *Config) {
	up.SetTimeouts(
		time.Duration(cfg.Xiaohuanxiong.Upstream.TimeoutSeconds)*time.Second,
		time.Duration(cfg.Xiaohuanxiong.Upstream.HeaderTimeoutSeconds)*time.Second,
		time.Duration(cfg.Xiaohuanxiong.Upstream.IdleTimeoutSeconds)*time.Second,
	)
	up.SetIdentity("", cfg.Xiaohuanxiong.Upstream.ClientVersion)
	up.SetChatSendDeviceID(cfg.Xiaohuanxiong.Device.ChatSendDeviceID)
	llm, authBase := cfg.Xiaohuanxiong.Upstream.LLMBase, cfg.Xiaohuanxiong.Upstream.AuthBase
	if llm == "" {
		llm = xhxupstream.LLMBase
	}
	if authBase == "" {
		authBase = xhxupstream.AuthBase
	}
	up.SetAgentHosts(llm, authBase)
	points, origin := cfg.Xiaohuanxiong.Upstream.PointsBase, cfg.Xiaohuanxiong.Upstream.Origin
	if points == "" {
		points = xhxupstream.PointsBase
	}
	if origin == "" {
		origin = xhxupstream.Origin
	}
	up.SetAPIHosts(points, origin)
}
