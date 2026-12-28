// xiaohuanxiong_config.go 小浣熊 provider 的配置段（与 WorkBuddy 的 auth/state/pool 分离）。
package main

import (
	"fmt"
	"strings"
)

// XiaohuanxiongConfig 小浣熊（xiaohuanxiong.com）反代配置。
// 公共项（api_key、超时、prompt、schedule、日志等）仍用顶层现有字段，不重复。
type XiaohuanxiongConfig struct {
	Enabled bool   `json:"enabled"`
	AuthDir string `json:"auth_dir"` // 默认 ./auths/xhx，不能与 WorkBuddy auth_dir 相同
	// StateFile 小浣熊池状态（与 WorkBuddy state.json 分开）。
	StateFile     string `json:"state_file"`
	DefaultModel  string `json:"default_model"`
	ModelPrefix   string `json:"model_prefix"` // /v1/models 里的小浣熊模型前缀，默认 xhx:
	IncludeHidden bool   `json:"include_upstream_hidden"`

	Upstream struct {
		LLMBase              string `json:"llm_base"`
		AuthBase             string `json:"auth_base"`
		PointsBase           string `json:"points_base"`
		Origin               string `json:"origin"`
		ClientVersion        string `json:"client_version"`
		TimeoutSeconds       int    `json:"timeout_seconds"`
		HeaderTimeoutSeconds int    `json:"header_timeout_seconds"`
		IdleTimeoutSeconds   int    `json:"idle_timeout_seconds"`
	} `json:"upstream"`

	Pool struct {
		MaxInFlight int `json:"max_in_flight"`
	} `json:"pool"`

	Device struct {
		// ChatSendDeviceID：chat 请求是否带 X-Client-Device-ID。xhx2api 带、hub 明确不带，
		// 这是当前最大冲突项；默认 false（按 hub）先用开关保留 A/B 能力。
		ChatSendDeviceID bool `json:"chat_send_device_id"`
	} `json:"device"`
}

func defaultXiaohuanxiongConfig() XiaohuanxiongConfig {
	var x XiaohuanxiongConfig
	x.Enabled = true
	x.AuthDir = "./auths/xhx"
	x.StateFile = "./data/xhx-state.json"
	x.ModelPrefix = "xhx:"
	x.IncludeHidden = true
	x.Upstream.TimeoutSeconds = 120
	x.Upstream.HeaderTimeoutSeconds = 120
	x.Upstream.IdleTimeoutSeconds = 300
	x.Pool.MaxInFlight = 3
	return x
}

func (x *XiaohuanxiongConfig) normalize(mainAuthDir, mainStateFile string) error {
	x.AuthDir = strings.TrimSpace(x.AuthDir)
	if x.AuthDir == "" {
		x.AuthDir = "./auths/xhx"
	}
	x.StateFile = strings.TrimSpace(x.StateFile)
	if x.StateFile == "" {
		x.StateFile = "./data/xhx-state.json"
	}
	x.ModelPrefix = strings.TrimSpace(x.ModelPrefix)
	if x.ModelPrefix == "" {
		x.ModelPrefix = "xhx:"
	}
	if strings.ContainsAny(x.ModelPrefix, " \t\r\n") {
		return fmt.Errorf("xiaohuanxiong.model_prefix 不能包含空白")
	}
	if !strings.HasSuffix(x.ModelPrefix, ":") {
		x.ModelPrefix += ":"
	}
	if x.ModelPrefix == "cn:" || x.ModelPrefix == "global:" {
		return fmt.Errorf("xiaohuanxiong.model_prefix 不能使用 cn:/global:（那是 WorkBuddy 的 realm 前缀）")
	}
	if x.AuthDir == mainAuthDir {
		return fmt.Errorf("xiaohuanxiong.auth_dir 不能与顶层 auth_dir 相同（会混读两个 provider 的凭证）")
	}
	if x.StateFile == mainStateFile {
		return fmt.Errorf("xiaohuanxiong.state_file 不能与顶层 state_file 相同（会混写两个 provider 的池状态）")
	}
	if x.Upstream.TimeoutSeconds <= 0 {
		x.Upstream.TimeoutSeconds = 120
	}
	if x.Upstream.HeaderTimeoutSeconds <= 0 {
		x.Upstream.HeaderTimeoutSeconds = x.Upstream.TimeoutSeconds
	}
	if x.Upstream.IdleTimeoutSeconds <= 0 {
		x.Upstream.IdleTimeoutSeconds = 300
	}
	if x.Pool.MaxInFlight <= 0 {
		x.Pool.MaxInFlight = 3
	}
	return nil
}
