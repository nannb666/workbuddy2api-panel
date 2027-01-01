// Package session 的请求会话识别：显式 Header/body 会话键、父子会话与 LCP 输入。
package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// RequestInfo 一次请求解析出的会话身份。
type RequestInfo struct {
	SessionID       string
	ParentSessionID string
	DerivedID       string
	IsFork          bool
	IsSubagent      bool
	IsGuardian      bool
	ClientType      string
	Explicit        bool
	Turns           []CanonicalTurn
}

// LookupResult 请求粘性查询结果。
type LookupResult struct {
	UID             string
	OK              bool
	Preserved       bool
	SessionKey      string
	FallbackHit     bool
	LCP             bool
	LCPMatched      bool
	LCPFingerprints []string
	LCPMinPrefix    int
	LCPParent       string
	LCPAccess       uint64
}

var legacyClaudeSessionPattern = regexp.MustCompile(`session_([A-Za-z0-9-]+)`)

// CallerScope 把下游 API key 变成不可逆的 LCP 命名空间。
func CallerScope(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("workbuddy2api:caller-scope:v1\x00" + value))
	return hex.EncodeToString(sum[:])
}

// LCPNamespace 构造 CLIProxyAPI 风格的 LCP 命名空间。
func LCPNamespace(provider, model, callerScope string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	callerScope = strings.TrimSpace(callerScope)
	if provider == "" || model == "" || callerScope == "" {
		return ""
	}
	return "lcp:v1::" + provider + "::" + model + "::" + callerScope
}

// ExtractRequest 从 HTTP Header 与 body 解析会话身份、父子关系和 LCP 轮次。
// 优先级对齐 CLIProxyAPI：显式 Header → Claude metadata → body 显式键 → 现有派生键。
func ExtractRequest(headers http.Header, body []byte) RequestInfo {
	var obj map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &obj)
	}
	info := RequestInfo{}
	parentCandidate := ""
	forkedFrom := ""

	if obj != nil {
		parentCandidate = firstBodyString(obj, parentPaths...)
		forkedFrom = firstBodyString(obj, forkPaths...)
		if parentCandidate == "" {
			if sid, parent, _ := claudeMetadataIdentities(obj); parent != "" {
				parentCandidate = parent
				_ = sid
			}
		}
	}

	if v := headerValue(headers, "X-Openai-Subagent"); strings.EqualFold(strings.TrimSpace(v), "guardian") {
		info.IsGuardian = true
	}

	// 1. Claude Code Header
	if sid := headerValue(headers, "X-Claude-Code-Session-Id"); sid != "" {
		info.ClientType = "claude"
		agentID := headerValue(headers, "X-Claude-Code-Agent-Id")
		if agentID == "" && obj != nil {
			agentID = firstBodyString(obj, "metadata.agent_id", "metadata.subagent_id")
		}
		parentAgentID := headerValue(headers, "X-Claude-Code-Parent-Agent-Id")
		if parentAgentID == "" && obj != nil {
			parentAgentID = firstBodyString(obj, "metadata.parent_agent_id", "metadata.parentAgentId")
		}
		if agentID != "" && agentID != "main" {
			info.SessionID = "claude:" + sid + ":agent:" + agentID
			info.ParentSessionID = "claude:" + sid
			if parentAgentID != "" && parentAgentID != "main" && parentAgentID != agentID {
				info.ParentSessionID = "claude:" + sid + ":agent:" + parentAgentID
			} else if parentCandidate != "" && parentCandidate != sid {
				info.ParentSessionID = "claude:" + parentCandidate
			}
			info.IsSubagent = true
		} else {
			info.SessionID = "claude:" + sid
			if parentCandidate != "" && parentCandidate != sid {
				info.ParentSessionID = "claude:" + parentCandidate
				info.IsSubagent = true
			}
		}
		info.Explicit = true
		return finalizeRequestInfo(info, obj, forkedFrom)
	}

	// 2. Claude Code metadata.user_id
	if obj != nil {
		if sid, parent, agentID := claudeMetadataIdentities(obj); sid != "" {
			info.ClientType = "claude"
			if agentID != "" && agentID != "main" {
				info.SessionID = "claude:" + sid + ":agent:" + agentID
				info.ParentSessionID = "claude:" + sid
				info.IsSubagent = true
			} else {
				info.SessionID = "claude:" + sid
				if parent != "" && parent != sid {
					info.ParentSessionID = "claude:" + parent
					info.IsSubagent = true
				} else if parentCandidate != "" && parentCandidate != sid {
					info.ParentSessionID = "claude:" + parentCandidate
					info.IsSubagent = true
				}
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
	}

	// 3. Codex / Session-Id Header
	if sid := headerValue(headers, "Session-Id", "Session_id"); sid != "" {
		info.ClientType = "codex"
		info.SessionID = "codex:" + sid
		parentThread := headerValue(headers, "X-Parent-Thread-Id", "X-Parent-Thread-ID")
		if forkedFrom != "" {
			info.ParentSessionID = "codex:" + forkedFrom
			info.IsFork = true
		} else if parentThread != "" && parentThread != sid {
			info.ParentSessionID = "codex:" + parentThread
			info.IsSubagent = true
		} else if parentCandidate != "" && parentCandidate != sid {
			info.ParentSessionID = "codex:" + parentCandidate
			info.IsSubagent = true
		}
		info.Explicit = true
		return finalizeRequestInfo(info, obj, forkedFrom)
	}

	// 4. Antigravity CLI
	if sid := headerValue(headers, "X-Http-Session-Id"); sid != "" {
		info.ClientType = "agy"
		info.SessionID = "agy:" + sid
		parentSID := headerValue(headers, "X-Parent-Session-ID", "X-Parent-Session-Id", "X-Parent-ID", "X-Parent-Id")
		if parentSID == "" {
			parentSID = parentCandidate
		}
		if parentSID != "" && parentSID != sid {
			info.ParentSessionID = "agy:" + parentSID
			info.IsSubagent = true
		}
		info.Explicit = true
		return finalizeRequestInfo(info, obj, forkedFrom)
	}

	// 5. 通用 Header（对齐 CLIProxyAPI 的各类显式会话信号）
	headerSpecs := []struct {
		names       []string
		prefix      string
		client      string
		parentNames []string
		parentPref  string
	}{
		{[]string{"x-deepseek-harness-session-id"}, "deepseek:", "deepseek-harness", []string{"x-deepseek-harness-parent-session-id", "X-Parent-Session-ID", "X-Parent-ID"}, "deepseek:"},
		{[]string{"X-Session-ID"}, "header:", "generic", []string{"X-Parent-Session-ID", "X-Parent-Session-Id", "X-Parent-ID", "X-Parent-Id"}, "header:"},
		{[]string{"X-Session-Affinity"}, "affinity:", "opencode", []string{"X-Parent-Session-Affinity", "X-Parent-Session-ID", "X-Parent-ID", "X-Parent-Id"}, "affinity:"},
		{[]string{"X-Slot-Session-Id"}, "slot:", "pi", []string{"X-Parent-Slot-Session-Id", "X-Parent-Session-ID", "X-Parent-Session-Id", "X-Parent-ID", "X-Parent-Id"}, "slot:"},
		{[]string{"X-Task-ID", "X-Task-Id", "X-Task_ID"}, "task:", "task", []string{"X-Parent-Task-ID", "X-Parent-Task-Id", "X-Parent-Session-ID", "X-Parent-Session-Id", "X-Parent-ID", "X-Parent-Id"}, "task:"},
		{[]string{"X-Conversation-Id"}, "conv:", "conv", []string{"X-Parent-Conversation-Id", "X-Parent-ID"}, "conv:"},
		{[]string{"X-Thread-Id"}, "thread:", "openai-thread", []string{"X-Parent-Thread-Id", "X-Parent-ID"}, "thread:"},
		{[]string{"X-Client-Request-Id"}, "clientreq:", "generic", []string{"X-Parent-Session-ID", "X-Parent-ID", "X-Parent-Id"}, "clientreq:"},
	}
	for _, spec := range headerSpecs {
		sid := headerValue(headers, spec.names...)
		if sid == "" {
			continue
		}
		info.ClientType = spec.client
		info.SessionID = spec.prefix + sid
		parent := headerValue(headers, spec.parentNames...)
		if parent == "" {
			parent = parentCandidate
		}
		if parent != "" && parent != sid {
			info.ParentSessionID = spec.parentPref + parent
			info.IsSubagent = true
		}
		info.Explicit = true
		return finalizeRequestInfo(info, obj, forkedFrom)
	}

	// 6. Body 显式会话键
	if obj != nil {
		// OpenAI thread
		if tid := firstBodyString(obj, "thread_id", "threadId", "metadata.thread_id"); tid != "" {
			info.ClientType = "openai-thread"
			info.SessionID = "thread:" + tid
			if parentCandidate != "" && parentCandidate != tid {
				info.ParentSessionID = "thread:" + parentCandidate
				if forkedFrom != "" {
					info.IsFork = true
				} else {
					info.IsSubagent = true
				}
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
		if sid := firstBodyString(obj, "session_id", "sessionId", "sessionID", "child_session_id", "childSessionId", "metadata.session_id", "metadata.sessionId", "metadata.sessionID", "extra_body.session_id", "extra_body.sessionId"); sid != "" {
			info.ClientType = "generic"
			agentID := firstBodyString(obj, "metadata.agent_id", "metadata.subagent_id")
			if agentID == "" {
				agentID = headerValue(headers, "x-agent-id")
			}
			if agentID != "" && agentID != "main" {
				info.SessionID = "session:" + sid + ":agent:" + agentID
				info.ParentSessionID = "session:" + sid
				info.IsSubagent = true
			} else {
				info.SessionID = "session:" + sid
				if parentCandidate != "" && parentCandidate != sid {
					info.ParentSessionID = "session:" + parentCandidate
					if forkedFrom != "" {
						info.IsFork = true
					} else {
						info.IsSubagent = true
					}
				}
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
		if tid := firstBodyString(obj, "task_id", "taskId", "taskID", "action_id", "actionId", "actionID", "metadata.task_id", "metadata.taskId", "metadata.action_id", "metadata.actionId"); tid != "" {
			info.ClientType = "task"
			info.SessionID = "task:" + tid
			if parentCandidate != "" && parentCandidate != tid {
				info.ParentSessionID = "task:" + parentCandidate
				if forkedFrom != "" {
					info.IsFork = true
				} else {
					info.IsSubagent = true
				}
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
		// prompt_cache_key 与 conversation 对象
		if pck := firstBodyString(obj, "prompt_cache_key", "promptCacheKey"); pck != "" {
			info.ClientType = "generic"
			info.SessionID = "pck:" + pck
			if parentCandidate != "" && parentCandidate != pck {
				info.ParentSessionID = "pck:" + parentCandidate
				info.IsSubagent = true
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
		if cid := bodyConversationID(obj); cid != "" {
			info.ClientType = "conv"
			info.SessionID = "conv:" + cid
			if parentCandidate != "" && parentCandidate != cid {
				info.ParentSessionID = "conv:" + parentCandidate
				info.IsSubagent = true
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
		if cid := firstBodyString(obj, "conversation_id", "conversationId", "chat_id", "chatId", "metadata.conversation_id", "extra_body.conversation_id"); cid != "" {
			info.ClientType = "conv"
			info.SessionID = "conv:" + cid
			if parentCandidate != "" && parentCandidate != cid {
				info.ParentSessionID = "conv:" + parentCandidate
				info.IsSubagent = true
			}
			info.Explicit = true
			return finalizeRequestInfo(info, obj, forkedFrom)
		}
	}

	// 7. 没有显式会话键：保留现有派生键兼容；LCP 会在 Router 里优先尝试。
	if derived := ExtractKey(body); derived != "" {
		info.DerivedID = derived
	}
	return finalizeRequestInfo(info, obj, forkedFrom)
}

func finalizeRequestInfo(info RequestInfo, obj map[string]any, forkedFrom string) RequestInfo {
	if forkedFrom != "" && !info.IsFork {
		info.IsFork = true
		if info.ParentSessionID == "" {
			info.ParentSessionID = "fork:" + forkedFrom
		}
		info.IsSubagent = false
	}
	if info.ParentSessionID == info.SessionID {
		info.ParentSessionID = ""
	}
	if !info.IsFork && !info.IsSubagent && info.ParentSessionID != "" {
		info.IsSubagent = true
	}
	if info.IsGuardian && info.ParentSessionID != "" {
		// guardian 的父会话在 lookup 时用于继承；仍保留自己的主键。
		info.IsSubagent = true
	}
	if obj != nil {
		info.Turns = CanonicalTurnsFromMessages(mapMessages(obj["messages"]))
		if len(info.Turns) == 0 {
			info.Turns = CanonicalTurnsFromMessages(mapMessages(obj["input"]))
		}
	}
	info.SessionID = boundSessionID(info.SessionID)
	info.ParentSessionID = boundSessionID(info.ParentSessionID)
	return info
}

func boundSessionID(id string) string {
	if id == "" {
		return ""
	}
	if len(id) <= 256 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return id[:190] + "#" + hex.EncodeToString(sum[:])
}

func mapMessages(v any) []any {
	if arr, ok := v.([]any); ok {
		return arr
	}
	return nil
}

var parentPaths = []string{
	"parent_session_id", "parentSessionId", "parentSessionID",
	"parent_thread_id", "parentThreadId", "parentThreadID",
	"parent_conversation_id", "parentConversationId", "parentConversationID",
	"parent_id", "parentId", "parentID",
	"parent_task_id", "parentTaskId", "parentTaskID",
	"parent_action_id", "parentActionId", "parentActionID",
	"parent_subagent_id", "parentSubagentId",
	"parent_session", "parentSession",
	"forkSource.sessionId", "fork_source.session_id",
	"previousSessionId", "previous_session_id",
	"metadata.parent_session_id", "metadata.parentSessionId", "metadata.parentSessionID",
	"metadata.parent_thread_id", "metadata.parentThreadId",
	"metadata.parent_conversation_id", "metadata.parentConversationId",
	"metadata.parent_id", "metadata.parentId", "metadata.parentID",
	"metadata.parent_task_id", "metadata.parentTaskId",
	"metadata.parent_action_id", "metadata.parentActionId",
	"metadata.parent_subagent_id", "metadata.parentSubagentId",
	"metadata.parent_session", "metadata.parentSession",
	"metadata.parent_agent_id", "metadata.parentAgentId",
	"metadata.forkSource.sessionId", "metadata.previousSessionId",
	"extra_body.parent_session_id", "extra_body.parentSessionId",
	"extra_body.parent_thread_id", "extra_body.parentThreadId",
	"extra_body.parent_id", "extra_body.parentId",
	"extra_body.parent_task_id", "extra_body.parentTaskId",
	"extra_body.parent_action_id", "extra_body.parentActionId",
	"extra_body.parent_subagent_id", "extra_body.parentSubagentId",
	"extra_body.parent_session", "extra_body.parentSession",
}

var forkPaths = []string{
	"forked_from_thread_id", "forked_from_id",
	"forkSource.sessionId", "fork_source.session_id",
	"previousSessionId", "previous_session_id",
	"metadata.forked_from_thread_id", "metadata.forked_from_id",
	"metadata.forkSource.sessionId", "metadata.previousSessionId",
	"extra_body.forked_from_thread_id", "extra_body.forked_from_id",
	"extra_body.forkSource.sessionId", "extra_body.previousSessionId",
}

func firstBodyString(obj map[string]any, paths ...string) string {
	for _, path := range paths {
		if v, ok := lookupBodyPath(obj, path); ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return normalizeExplicitID(s)
			}
		}
	}
	return ""
}

func lookupBodyPath(obj map[string]any, path string) (any, bool) {
	parts := strings.Split(path, ".")
	var cur any = obj
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func bodyConversationID(obj map[string]any) string {
	if raw, ok := obj["conversation"]; ok {
		switch v := raw.(type) {
		case string:
			return normalizeExplicitID(v)
		case map[string]any:
			if id, ok := v["id"].(string); ok {
				return normalizeExplicitID(id)
			}
		}
	}
	return ""
}

func claudeMetadataIdentities(obj map[string]any) (sessionID, parentSessionID, agentID string) {
	raw, _ := lookupBodyPath(obj, "metadata.user_id")
	userID, _ := raw.(string)
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", "", ""
	}
	if strings.HasPrefix(userID, "{") {
		var parsed map[string]any
		if json.Unmarshal([]byte(userID), &parsed) == nil {
			return normalizeExplicitID(strOrEmpty(parsed["session_id"])),
				normalizeExplicitID(firstNonEmpty(strOrEmpty(parsed["parent_session_id"]), strOrEmpty(parsed["parent_agent_id"]), strOrEmpty(parsed["parent_id"]))),
				normalizeExplicitID(firstNonEmpty(strOrEmpty(parsed["agent_id"]), strOrEmpty(parsed["subagent_id"])))
		}
	}
	if m := legacyClaudeSessionPattern.FindStringSubmatch(userID); len(m) >= 2 {
		return normalizeExplicitID(m[1]), "", ""
	}
	return "", "", ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func normalizeExplicitID(raw string) string {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return ""
		}
	}
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 256 {
		return ""
	}
	return raw
}

func headerValue(headers http.Header, names ...string) string {
	if headers == nil {
		return ""
	}
	for _, name := range names {
		if value := normalizeExplicitID(headers.Get(name)); value != "" {
			return value
		}
		for key, values := range headers {
			if !strings.EqualFold(key, name) {
				continue
			}
			for _, value := range values {
				if normalized := normalizeExplicitID(value); normalized != "" {
					return normalized
				}
			}
		}
	}
	return ""
}

// LookupRequest 解析显式会话绑定/父会话继承，并在没有显式会话键时尝试 LCP。
func (r *Router) LookupRequest(info RequestInfo, namespace string, models []string) LookupResult {
	if r == nil {
		return LookupResult{}
	}
	now := time.Now()
	available := r.availableSetForModels(models)
	r.mu.Lock()
	defer r.mu.Unlock()

	if info.SessionID != "" {
		// 1) 主会话绑定
		if e, found := r.entries[info.SessionID]; found && !expired(e, now, r.cfg.TTL) {
			if available[e.uid] {
				r.touchLocked(info.SessionID, e.uid, now)
				r.cfg.Store.SetBind(info.SessionID, e.uid, r.cfg.TTL)
				return LookupResult{UID: e.uid, OK: true, SessionKey: info.SessionID}
			}
			return LookupResult{UID: e.uid, Preserved: true, SessionKey: info.SessionID}
		}
		// 2) 父会话/fallback alias（guardian、subagent、fork 均可继承）
		if info.ParentSessionID != "" && info.ParentSessionID != info.SessionID {
			if e, found := r.entries[info.ParentSessionID]; found && !expired(e, now, r.cfg.TTL) {
				if available[e.uid] {
					return LookupResult{UID: e.uid, OK: true, SessionKey: info.SessionID, FallbackHit: true}
				}
				return LookupResult{UID: e.uid, Preserved: true, SessionKey: info.SessionID, FallbackHit: true}
			}
		}
		return LookupResult{SessionKey: info.SessionID}
	}

	// 3) 无显式会话键：先尝试 LCP 前缀匹配。即使未命中，也要把指纹带回，
	// 让成功路径为新会话建立 LCP 绑定（对齐 CLIProxyAPI 的 LCP 主路径）。
	if namespace != "" && r.lcp != nil && len(info.Turns) > 0 {
		fingerprints, minPrefix := r.lcp.Prepare(info.Turns)
		if len(fingerprints) > 0 && minPrefix > 0 && minPrefix <= len(fingerprints) {
			base := LookupResult{
				SessionKey:      info.DerivedID,
				LCP:             true,
				LCPFingerprints: fingerprints,
				LCPMinPrefix:    minPrefix,
			}
			if match, ok := r.lcp.MatchFingerprints(namespace, fingerprints, minPrefix); ok {
				base.UID = match.AuthID
				base.SessionKey = match.SessionID
				base.LCPMatched = true
				base.LCPParent = match.ParentSessionID
				base.LCPAccess = match.AccessNumber
				if available[match.AuthID] {
					base.OK = true
				} else {
					base.Preserved = true
				}
			}
			return base
		}
	}

	// 4) 兼容旧 d- 派生键（LCP 未命中时）
	if info.DerivedID != "" {
		if e, found := r.entries[info.DerivedID]; found && !expired(e, now, r.cfg.TTL) {
			if available[e.uid] {
				r.touchLocked(info.DerivedID, e.uid, now)
				r.cfg.Store.SetBind(info.DerivedID, e.uid, r.cfg.TTL)
				return LookupResult{UID: e.uid, OK: true, SessionKey: info.DerivedID}
			}
			return LookupResult{UID: e.uid, Preserved: true, SessionKey: info.DerivedID}
		}
	}
	return LookupResult{SessionKey: info.DerivedID}
}

// BindRequest 在成功后写入显式会话/父子 alias 或 LCP 绑定。
// expectedUID 为请求开始时观察到的绑定号；rebind=true 表示本次是重新选择后的落绑。
func (r *Router) BindRequest(info RequestInfo, namespace, expectedUID, uid string, result LookupResult, rebind bool) string {
	if r == nil || uid == "" {
		return result.SessionKey
	}
	now := time.Now()
	if info.SessionID != "" {
		r.mu.Lock()
		e, found := r.entries[info.SessionID]
		canBind := !found || expired(e, now, r.cfg.TTL) || e.uid == expectedUID || rebind
		if canBind {
			r.touchLocked(info.SessionID, uid, now)
			// 普通会话同时维护父会话 alias；subagent/fork 只绑自身。
			if info.ParentSessionID != "" && info.ParentSessionID != info.SessionID && !info.IsFork && !info.IsSubagent {
				r.touchLocked(info.ParentSessionID, uid, now)
			}
		}
		r.mu.Unlock()
		if canBind {
			r.cfg.Store.SetBind(info.SessionID, uid, r.cfg.TTL)
			if info.ParentSessionID != "" && info.ParentSessionID != info.SessionID && !info.IsFork && !info.IsSubagent {
				r.cfg.Store.SetBind(info.ParentSessionID, uid, r.cfg.TTL)
			}
		}
		return info.SessionID
	}
	if result.LCP && len(result.LCPFingerprints) > 0 {
		if result.LCPMatched && !rebind {
			r.lcp.TouchFingerprints(namespace, result.LCPFingerprints, result.LCPMinPrefix, uid)
		} else {
			bindRes := r.lcp.BindFingerprintsWithResult(namespace, result.LCPFingerprints, result.LCPMinPrefix, uid)
			if bindRes.SessionID != "" {
				return bindRes.SessionID
			}
		}
		return result.SessionKey
	}
	if info.DerivedID != "" {
		r.mu.Lock()
		e, found := r.entries[info.DerivedID]
		canBind := !found || expired(e, now, r.cfg.TTL) || e.uid == expectedUID || rebind
		if canBind {
			r.touchLocked(info.DerivedID, uid, now)
		}
		r.mu.Unlock()
		if canBind {
			r.cfg.Store.SetBind(info.DerivedID, uid, r.cfg.TTL)
		}
		return info.DerivedID
	}
	return result.SessionKey
}

// RemoveRequest 按请求类型条件解绑（仅当仍绑定到 uid）。
func (r *Router) RemoveRequest(info RequestInfo, namespace, uid string, result LookupResult) {
	if r == nil || uid == "" {
		return
	}
	if info.SessionID != "" {
		r.UnbindIf(info.SessionID, uid)
		if info.ParentSessionID != "" && info.ParentSessionID != info.SessionID {
			r.UnbindIf(info.ParentSessionID, uid)
		}
		return
	}
	if result.LCP && namespace != "" {
		if result.SessionKey != "" {
			r.lcp.RemoveSession(namespace, result.SessionKey, uid)
		}
		if len(result.LCPFingerprints) > 0 {
			r.lcp.RemoveFingerprints(namespace, result.LCPFingerprints, uid)
		}
		return
	}
	if info.DerivedID != "" {
		r.UnbindIf(info.DerivedID, uid)
	}
}
