package pool

import "time"

// SessionStatusInfo 是最近一次 /v2/plugin/auth/sessions/status 只读探测的结果。
// 仅用于面板展示，不参与选号/禁用；不落盘（重启清零）。
type SessionStatusInfo struct {
	Revoked    bool      `json:"revoked"`
	Reason     string    `json:"reason,omitempty"`
	Title      string    `json:"title,omitempty"`
	Content    string    `json:"content,omitempty"`
	RevokedAt  time.Time `json:"revoked_at,omitempty"`
	CheckedAt  time.Time `json:"checked_at,omitempty"`
	HTTPStatus int       `json:"http_status,omitempty"`
}

// RecordSessionStatus 保存账号最近一次会话状态探测结果。
func (p *Pool) RecordSessionStatus(uid string, info SessionStatusInfo) {
	if uid == "" {
		return
	}
	if info.CheckedAt.IsZero() {
		info.CheckedAt = time.Now().UTC()
	}
	p.mu.Lock()
	if p.sessionStatuses == nil {
		p.sessionStatuses = map[string]SessionStatusInfo{}
	}
	p.sessionStatuses[uid] = info
	p.mu.Unlock()
}

// SessionStatus 返回账号最近一次会话状态探测结果。
func (p *Pool) SessionStatus(uid string) (SessionStatusInfo, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	info, ok := p.sessionStatuses[uid]
	return info, ok
}

// ClearSessionStatus 删除账号的会话状态缓存。
func (p *Pool) ClearSessionStatus(uid string) {
	p.mu.Lock()
	delete(p.sessionStatuses, uid)
	p.mu.Unlock()
}
