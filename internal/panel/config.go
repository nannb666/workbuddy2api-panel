// config.go 面板配置页接口：读取当前配置、校验并保存（热生效 + 重启项标注）。
//
// 分工：cmd/server 持有 Config 类型与校验逻辑（Load/normalize），此处只做
// HTTP 编排——GET 回显、POST 透传给注入的 SaveConfig 闭包（由 main 完成
// "校验 → 落盘 → 热应用 → 返回需重启字段列表"）。
package panel

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
)

// configEnvLocks 返回由 Docker 环境变量强制覆盖、面板不可编辑的配置路径→变量名。
// 当前把设备令牌 SDK 的目录、运行器与总开关纳入环境锁定。
func configEnvLocks() map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(os.Getenv("WB2A_DEVICE_TOKEN_SDK_DIR")) != "" {
		out["upstream.device_token_sdk_dir"] = "WB2A_DEVICE_TOKEN_SDK_DIR"
	}
	if strings.TrimSpace(os.Getenv("WB2A_DEVICE_TOKEN_SDK_ENABLED")) != "" {
		out["upstream.device_token_sdk_enabled"] = "WB2A_DEVICE_TOKEN_SDK_ENABLED"
	}
	if strings.TrimSpace(os.Getenv("WB2A_DEVICE_TOKEN_NODE")) != "" {
		out["upstream.device_token_node"] = "WB2A_DEVICE_TOKEN_NODE"
	}
	return out
}

// getConfig 返回当前配置文件内容与路径（前端按 schema 渲染表单）。
func (p *Panel) getConfig(w http.ResponseWriter, r *http.Request) {
	if p.cfg.LoadConfig == nil {
		writeErr(w, http.StatusNotImplemented, "config api not available")
		return
	}
	cfg, err := p.cfg.LoadConfig()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "load config: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"path":       p.cfg.ConfigPath,
		"config":     cfg,
		"env_locked": configEnvLocks(),
	})
}

// saveConfig 保存配置：body 直接是配置 JSON（前端按 schema 组装完整对象）。
// SaveConfig 闭包内部完成校验+落盘+热应用；校验失败返回 400 且不写盘。
func (p *Panel) saveConfig(w http.ResponseWriter, r *http.Request) {
	if p.cfg.SaveConfig == nil {
		writeErr(w, http.StatusNotImplemented, "config api not available")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	restartRequired, err := p.cfg.SaveConfig(raw)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if restartRequired == nil {
		restartRequired = []string{}
	}
	log.Printf("panel: 配置已保存（热生效完成；需重启字段 %d 个）", len(restartRequired))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"restart_required": restartRequired,
	})
}

// accountSortHandler 保存账号池表头排序（全局配置 panel.account_sort）。
//
// 走与配置页同一条 SaveConfig 通道：只提交 panel.account_sort 这一小段，main 的
// saveConfig 会与现有配置深合并、校验、落盘，再回调 SetAccountSort 更新内存镜像。
// 键的合法性由 cmd/server 的 normalize 统一兜底（非法键 → 默认顺序），此处不复制白名单，
// 避免两份白名单漂移。响应回显落盘后的真实值，前端据此纠正本地状态。
func (p *Panel) accountSortHandler(w http.ResponseWriter, r *http.Request) {
	if p.cfg.SaveConfig == nil {
		writeErr(w, http.StatusNotImplemented, "config api not available")
		return
	}
	var in AccountSort
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "parse body: "+err.Error())
		return
	}
	raw, err := json.Marshal(map[string]any{"panel": map[string]any{"account_sort": in}})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "marshal config: "+err.Error())
		return
	}
	if _, err := p.cfg.SaveConfig(raw); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "account_sort": p.AccountSort()})
}
