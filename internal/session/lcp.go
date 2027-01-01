// Package session 的 Merkle 前缀会话匹配（对齐 CLIProxyAPI 的 LCP 语义）。
//
// 设计要点：
//   - 把请求消息规范化成轮次（CanonicalTurn），每轮生成稳定指纹；
//   - 用滚动哈希构造前缀键（Merkle 前缀链），按最长公共前缀匹配历史会话；
//   - 前缀只包含 system 时不做匹配，避免共享系统提示词误判为同一会话；
//   - 命中后若请求在前缀后分叉，识别为 fork，并生成新的子会话 ID；
//   - 支持尾部重叠的 compaction 续接；
//   - 进程内 LRU + TTL，有组数/前缀数上限。
package session

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	canonicalTurnVersion      = "workbuddy2api-session-turn-v1"
	largePartThreshold        = 16 * 1024
	sparseFingerprintBytes    = 12 * 1024
	defaultMatcherMaxTurns    = 1024
	defaultMatcherMaxGroups   = 4096
	defaultMatcherMaxPrefixes = 262144
	maxCanonicalTurns         = 4096
	minCompactionOverlapTurns = 2
	maxCompactionProbeWindow  = 32
)

var (
	lcpISO8601Pattern = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b`)
	lcpUUIDPattern    = regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-5][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}\b`)
	lcpThinkPattern   = regexp.MustCompile(`(?is)\s*<(?:think|thinking)>.*?</(?:think|thinking)>\s*`)
)

// CanonicalPart 规范化的消息片段。
type CanonicalPart struct {
	Kind         string `json:"kind"`
	MIME         string `json:"mime,omitempty"`
	Value        string `json:"value"`
	Digest       string `json:"digest,omitempty"`
	OriginalSize int    `json:"original_size,omitempty"`
	Sampled      bool   `json:"sampled,omitempty"`
}

// CanonicalTurn 一轮规范化对话。
type CanonicalTurn struct {
	Role  string          `json:"role"`
	Parts []CanonicalPart `json:"parts"`
}

// MerklePrefixMatch LCP 命中结果。
type MerklePrefixMatch struct {
	AuthID          string
	SessionID       string
	ParentSessionID string
	PrefixLength    int
	IsFork          bool
	IsCompaction    bool
	NodeKind        string
	AccessNumber    uint64
}

// MerklePrefixMatcherConfig 控制 LCP 索引的容量与时钟。
type MerklePrefixMatcherConfig struct {
	TTL         time.Duration
	MaxTurns    int
	MaxGroups   int
	MaxPrefixes int
	NowFunc     func() time.Time
}

type lcpNamespace struct {
	groups   map[string]*lcpGroup
	prefixes map[string]map[string]*lcpGroup
	tails    map[string]map[*lcpGroup]struct{}
}

type lcpGroup struct {
	key               string
	namespace         string
	authID            string
	sessionID         string
	parentSessionID   string
	minPrefixLength   int
	isFork            bool
	isCompaction      bool
	nodeKind          string
	environmentDigest string
	fingerprints      []string
	tailFingerprints  []string
	prefixKeys        []string
	expiresAt         time.Time
	lastAccessNumber  uint64
}

// MerklePrefixMatcher 前缀匹配器，并发安全。
type MerklePrefixMatcher struct {
	mu            sync.Mutex
	ttl           time.Duration
	maxTurns      int
	maxGroups     int
	maxPrefixes   int
	nowFunc       func() time.Time
	groups        map[string]*lcpNamespace
	lru           *list.List
	lruElements   map[*lcpGroup]*list.Element
	groupCount    int
	prefixCount   int
	accessCounter uint64
	operations    uint64
}

// NewMerklePrefixMatcher 创建默认容量的一小时 LCP 匹配器。
func NewMerklePrefixMatcher(ttl time.Duration) *MerklePrefixMatcher {
	return NewMerklePrefixMatcherWithConfig(MerklePrefixMatcherConfig{TTL: ttl})
}

// NewMerklePrefixMatcherWithConfig 创建指定配置的匹配器。
func NewMerklePrefixMatcherWithConfig(cfg MerklePrefixMatcherConfig) *MerklePrefixMatcher {
	if cfg.TTL <= 0 {
		cfg.TTL = time.Hour
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = defaultMatcherMaxTurns
	}
	if cfg.MaxGroups <= 0 {
		cfg.MaxGroups = defaultMatcherMaxGroups
	}
	if cfg.MaxPrefixes <= 0 {
		cfg.MaxPrefixes = defaultMatcherMaxPrefixes
	}
	if cfg.MaxPrefixes < cfg.MaxTurns {
		cfg.MaxPrefixes = cfg.MaxTurns
	}
	nowFunc := cfg.NowFunc
	if nowFunc == nil {
		nowFunc = time.Now
	}
	return &MerklePrefixMatcher{
		ttl:         cfg.TTL,
		maxTurns:    cfg.MaxTurns,
		maxGroups:   cfg.MaxGroups,
		maxPrefixes: cfg.MaxPrefixes,
		nowFunc:     nowFunc,
		groups:      make(map[string]*lcpNamespace),
		lru:         list.New(),
		lruElements: make(map[*lcpGroup]*list.Element),
	}
}

// SetTTL 热更新 TTL（已有条目在下一次访问/清理时按新 TTL 判断）。
func (m *MerklePrefixMatcher) SetTTL(ttl time.Duration) {
	if m == nil || ttl <= 0 {
		return
	}
	m.mu.Lock()
	m.ttl = ttl
	m.mu.Unlock()
}

func (m *MerklePrefixMatcher) now() time.Time {
	if m != nil && m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

// FastTurnFingerprint 生成单轮稳定指纹。
func FastTurnFingerprint(turn CanonicalTurn) string {
	turn = normalizeCanonicalTurn(turn)
	hash := sha256.New()
	writeFingerprintField(hash, canonicalTurnVersion)
	writeFingerprintField(hash, turn.Role)
	for _, part := range turn.Parts {
		writeFingerprintField(hash, part.Kind)
		writeFingerprintField(hash, part.MIME)
		writeFingerprintField(hash, strconv.Itoa(part.OriginalSize))
		if turn.Role != "system" || !part.Sampled {
			writeFingerprintField(hash, part.Digest)
		}
		value := part.Value
		if !part.Sampled && (part.OriginalSize > largePartThreshold || len(value) > largePartThreshold) {
			value = sparseSample(value, sparseFingerprintBytes)
		}
		writeFingerprintField(hash, value)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func writeFingerprintField(hash interface{ Write([]byte) (int, error) }, value string) {
	_, _ = hash.Write([]byte(strconv.Itoa(len(value))))
	_, _ = hash.Write([]byte(":"))
	_, _ = hash.Write([]byte(value))
	_, _ = hash.Write([]byte("\x00"))
}

func sparseSample(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	third := limit / 3
	return value[:third] + "\x00" + value[len(value)/2-third/2:len(value)/2+third/2] + "\x00" + value[len(value)-third:]
}

func normalizeCanonicalTurn(turn CanonicalTurn) CanonicalTurn {
	role := canonicalRole(turn.Role)
	parts := make([]CanonicalPart, 0, len(turn.Parts))
	for _, part := range turn.Parts {
		if part.Kind == "" {
			part.Kind = "text"
		}
		if role == "system" && part.Kind == "text" {
			part.Value = normalizeText(part.Value, true)
		}
		if part.Value != "" {
			sum := sha256.Sum256([]byte(part.Value))
			part.Digest = hex.EncodeToString(sum[:])
			part.OriginalSize = len(part.Value)
			if len(part.Value) > largePartThreshold {
				part.Sampled = true
				part.Value = sparseSample(part.Value, sparseFingerprintBytes)
			}
		}
		parts = append(parts, part)
	}
	return CanonicalTurn{Role: role, Parts: parts}
}

func canonicalRole(role string) string {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "developer", "system":
		return "system"
	case "assistant", "model":
		return "assistant"
	case "user":
		return "user"
	case "tool", "function":
		return "tool"
	default:
		return strings.ToLower(strings.TrimSpace(role))
	}
}

func normalizeText(value string, maskSystemDynamics bool) string {
	value = strings.TrimSpace(value)
	if !maskSystemDynamics {
		return value
	}
	value = lcpThinkPattern.ReplaceAllString(value, " ")
	value = lcpISO8601Pattern.ReplaceAllString(value, "<ts>")
	value = lcpUUIDPattern.ReplaceAllString(value, "<uuid>")
	return value
}

// CanonicalTurnsFromMessages 把 OpenAI chat messages 转成规范轮次。
func CanonicalTurnsFromMessages(messages []any) []CanonicalTurn {
	if len(messages) == 0 {
		return nil
	}
	turns := make([]CanonicalTurn, 0, len(messages))
	for _, raw := range messages {
		msg, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		role := canonicalRole(strOrEmpty(msg["role"]))
		parts := make([]CanonicalPart, 0, 2)
		appendContentParts(&parts, msg["content"])
		if calls, ok := msg["tool_calls"].([]any); ok {
			for _, callRaw := range calls {
				call, ok := callRaw.(map[string]any)
				if !ok {
					continue
				}
				fn, _ := call["function"].(map[string]any)
				name := ""
				args := ""
				if fn != nil {
					name = strOrEmpty(fn["name"])
					switch v := fn["arguments"].(type) {
					case string:
						args = v
					default:
						if b, err := json.Marshal(v); err == nil {
							args = string(b)
						}
					}
				}
				parts = append(parts, CanonicalPart{Kind: "tool_call", Value: name + "\x00" + args})
			}
		}
		if id := strOrEmpty(msg["tool_call_id"]); id != "" {
			parts = append(parts, CanonicalPart{Kind: "tool_call_id", Value: id})
		}
		if len(parts) == 0 {
			parts = append(parts, CanonicalPart{Kind: "text", Value: ""})
		}
		turns = append(turns, CanonicalTurn{Role: role, Parts: parts})
	}
	return turns
}

func appendContentParts(parts *[]CanonicalPart, content any) {
	switch v := content.(type) {
	case string:
		*parts = append(*parts, CanonicalPart{Kind: "text", Value: v})
	case []any:
		for _, raw := range v {
			part, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			typ := strings.ToLower(strOrEmpty(part["type"]))
			switch typ {
			case "", "text", "input_text", "output_text":
				*parts = append(*parts, CanonicalPart{Kind: "text", Value: strOrEmpty(part["text"])})
			case "image", "image_url", "input_image":
				*parts = append(*parts, CanonicalPart{Kind: "image"})
			default:
				if b, err := json.Marshal(part); err == nil {
					*parts = append(*parts, CanonicalPart{Kind: typ, Value: string(b)})
				}
			}
		}
	}
}

// Prepare 返回截断后的轮次指纹与最小前缀长度。
func (m *MerklePrefixMatcher) Prepare(turns []CanonicalTurn) ([]string, int) {
	if m == nil {
		return nil, 0
	}
	return m.fingerprints(turns), minimumAffinityPrefixLength(turns)
}

// MatchFingerprints 返回最长前缀匹配。
func (m *MerklePrefixMatcher) MatchFingerprints(namespace string, fingerprints []string, minPrefixLength int) (MerklePrefixMatch, bool) {
	if m == nil || namespace == "" {
		return MerklePrefixMatch{}, false
	}
	var ok bool
	if fingerprints, minPrefixLength, ok = m.sanitizeFingerprints(fingerprints, minPrefixLength); !ok {
		return MerklePrefixMatch{}, false
	}
	tailFingerprints := extractTailFingerprints(fingerprints)
	envDigest := fallbackEnvironmentDigest(fingerprints, minPrefixLength)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepareLocked()
	return m.matchLocked(namespace, fingerprints, tailFingerprints, envDigest, minPrefixLength, m.now())
}

// BindFingerprints 记录/更新一个前缀序列的绑定，返回稳定会话 ID。
func (m *MerklePrefixMatcher) BindFingerprints(namespace string, fingerprints []string, minPrefixLength int, authID string) string {
	return m.BindFingerprintsWithResult(namespace, fingerprints, minPrefixLength, authID).SessionID
}

// BindFingerprintsWithResult 记录/更新绑定并返回会话信息。
func (m *MerklePrefixMatcher) BindFingerprintsWithResult(namespace string, fingerprints []string, minPrefixLength int, authID string) MerklePrefixBindResult {
	if m == nil || strings.TrimSpace(namespace) == "" || strings.TrimSpace(authID) == "" {
		return MerklePrefixBindResult{}
	}
	var ok bool
	if fingerprints, minPrefixLength, ok = m.sanitizeFingerprints(fingerprints, minPrefixLength); !ok {
		return MerklePrefixBindResult{}
	}
	tailFingerprints := extractTailFingerprints(fingerprints)
	envDigest := fallbackEnvironmentDigest(fingerprints, minPrefixLength)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepareLocked()
	return m.bindLocked(namespace, fingerprints, tailFingerprints, envDigest, minPrefixLength, strings.TrimSpace(authID), m.now())
}

// MerklePrefixBindResult 绑定结果。
type MerklePrefixBindResult struct {
	SessionID       string
	ParentSessionID string
	IsFork          bool
	IsCompaction    bool
	NodeKind        string
	AccessNumber    uint64
}

// TouchFingerprints 刷新已有绑定；若绑定已切换到其他账号则返回 false（延迟成功不覆盖）。
func (m *MerklePrefixMatcher) TouchFingerprints(namespace string, fingerprints []string, minPrefixLength int, authID string) bool {
	if m == nil || namespace == "" || authID == "" {
		return false
	}
	var ok bool
	if fingerprints, minPrefixLength, ok = m.sanitizeFingerprints(fingerprints, minPrefixLength); !ok {
		return false
	}
	tailFingerprints := extractTailFingerprints(fingerprints)
	envDigest := fallbackEnvironmentDigest(fingerprints, minPrefixLength)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prepareLocked()
	ns := m.namespaceLocked(namespace)
	if ns.groups[sequenceKey(fingerprints)] == nil {
		// 成功请求把会话延伸到更长前缀时，为当前序列建立绑定；后续失败可按
		// sessionID 精确清理，而不只是清理旧前缀。
		m.bindLocked(namespace, fingerprints, tailFingerprints, envDigest, minPrefixLength, authID, m.now())
		return true
	}
	return m.touchLocked(namespace, fingerprints, tailFingerprints, envDigest, minPrefixLength, authID, m.now())
}

// SessionCount 返回当前仍有效的 LCP 逻辑会话数（按 sessionID 去重，过滤过期组）。
func (m *MerklePrefixMatcher) SessionCount() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	seen := make(map[string]struct{})
	for _, ns := range m.groups {
		for _, group := range ns.groups {
			if group == nil || group.sessionID == "" || !now.Before(group.expiresAt) {
				continue
			}
			seen[group.sessionID] = struct{}{}
		}
	}
	return len(seen)
}

// RemoveFingerprints 仅当当前绑定仍是 authID 时删除该前缀序列。
func (m *MerklePrefixMatcher) RemoveFingerprints(namespace string, fingerprints []string, authID string) bool {
	if m == nil || namespace == "" || authID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ns := m.groups[namespace]
	if ns == nil {
		return false
	}
	group := ns.groups[sequenceKey(fingerprints)]
	if group == nil || group.authID != authID {
		return false
	}
	m.removeGroupLocked(group)
	return true
}

// RemoveSession 删除某会话在 namespace 下绑定到 authID 的所有 LCP 组。
func (m *MerklePrefixMatcher) RemoveSession(namespace, sessionID, authID string) bool {
	if m == nil || namespace == "" || sessionID == "" || authID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ns := m.groups[namespace]
	if ns == nil {
		return false
	}
	var targets []*lcpGroup
	for _, group := range ns.groups {
		if group != nil && group.sessionID == sessionID && group.authID == authID {
			targets = append(targets, group)
		}
	}
	for _, group := range targets {
		m.removeGroupLocked(group)
	}
	return len(targets) > 0
}

// InvalidateAuth 删除某账号的所有 LCP 绑定。
func (m *MerklePrefixMatcher) InvalidateAuth(authID string) {
	if m == nil || authID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var targets []*lcpGroup
	for _, ns := range m.groups {
		for _, group := range ns.groups {
			if group.authID == authID {
				targets = append(targets, group)
			}
		}
	}
	for _, group := range targets {
		m.removeGroupLocked(group)
	}
}

func (m *MerklePrefixMatcher) fingerprints(turns []CanonicalTurn) []string {
	if len(turns) == 0 {
		return nil
	}
	limit := len(turns)
	if limit > maxCanonicalTurns {
		limit = maxCanonicalTurns
	}
	out := make([]string, 0, limit)
	for _, turn := range turns[:limit] {
		out = append(out, FastTurnFingerprint(turn))
	}
	return out
}

func (m *MerklePrefixMatcher) sanitizeFingerprints(fingerprints []string, minPrefixLength int) ([]string, int, bool) {
	if len(fingerprints) == 0 || minPrefixLength <= 0 || minPrefixLength > len(fingerprints) {
		return nil, 0, false
	}
	maxTurns := m.maxTurns
	if maxTurns <= 0 {
		maxTurns = defaultMatcherMaxTurns
	}
	if len(fingerprints) > maxTurns {
		fingerprints = fingerprints[:maxTurns]
		if minPrefixLength > len(fingerprints) {
			return nil, 0, false
		}
	}
	return fingerprints, minPrefixLength, true
}

func (m *MerklePrefixMatcher) prepareLocked() {
	if m.groups == nil {
		m.groups = make(map[string]*lcpNamespace)
	}
	if m.lru == nil {
		m.lru = list.New()
	}
	if m.lruElements == nil {
		m.lruElements = make(map[*lcpGroup]*list.Element)
	}
	m.operations++
	if m.operations%128 == 0 {
		m.cleanupLocked(m.now())
	}
}

func (m *MerklePrefixMatcher) namespaceLocked(namespace string) *lcpNamespace {
	ns := m.groups[namespace]
	if ns == nil {
		ns = &lcpNamespace{
			groups:   make(map[string]*lcpGroup),
			prefixes: make(map[string]map[string]*lcpGroup),
			tails:    make(map[string]map[*lcpGroup]struct{}),
		}
		m.groups[namespace] = ns
	}
	return ns
}

func (m *MerklePrefixMatcher) touchLocked(namespace string, fingerprints, tailFingerprints []string, envDigest string, minPrefixLength int, authID string, now time.Time) bool {
	ns := m.namespaceLocked(namespace)
	key := sequenceKey(fingerprints)
	existing := ns.groups[key]
	if existing == nil {
		return false
	}
	if !now.Before(existing.expiresAt) {
		m.removeGroupLocked(existing)
		return false
	}
	if existing.authID != authID && existing.authID != "" && existing.authID != "home-pending" {
		return false
	}
	existing.authID = authID
	existing.expiresAt = now.Add(m.ttl)
	existing.lastAccessNumber = m.nextAccessNumberLocked()
	existing.environmentDigest = envDigest
	if len(tailFingerprints) > 0 && !equalStrings(existing.tailFingerprints, tailFingerprints) {
		m.removeGroupLocked(existing)
		existing.tailFingerprints = tailFingerprints
		m.addGroupLocked(existing)
		return true
	}
	if element := m.lruElements[existing]; element != nil {
		m.lru.MoveToBack(element)
	}
	return true
}

func (m *MerklePrefixMatcher) bindLocked(namespace string, fingerprints, tailFingerprints []string, envDigest string, minPrefixLength int, authID string, now time.Time) MerklePrefixBindResult {
	ns := m.namespaceLocked(namespace)
	key := sequenceKey(fingerprints)
	if existing := ns.groups[key]; existing != nil {
		if now.Before(existing.expiresAt) {
			result := MerklePrefixBindResult{
				SessionID:       existing.sessionID,
				ParentSessionID: existing.parentSessionID,
				IsFork:          existing.isFork,
				IsCompaction:    existing.isCompaction,
				NodeKind:        existing.nodeKind,
			}
			m.removeGroupLocked(existing)
			existing.authID = authID
			existing.expiresAt = now.Add(m.ttl)
			existing.environmentDigest = envDigest
			existing.tailFingerprints = tailFingerprints
			m.addGroupLocked(existing)
			result.AccessNumber = existing.lastAccessNumber
			return result
		}
		m.removeGroupLocked(existing)
	}
	sessionID := ""
	parentSessionID := ""
	isFork := false
	isCompaction := false
	nodeKind := ""
	if match, ok := m.matchLocked(namespace, fingerprints, tailFingerprints, envDigest, minPrefixLength, now); ok {
		sessionID = match.SessionID
		parentSessionID = match.ParentSessionID
		isFork = match.IsFork
		isCompaction = match.IsCompaction
		nodeKind = match.NodeKind
	}
	prefixKeys := rollingPrefixKeys(fingerprints)
	if sessionID == "" {
		firstKey := ""
		if len(prefixKeys) > 0 {
			index := 0
			if minPrefixLength > 0 && minPrefixLength <= len(prefixKeys) {
				index = minPrefixLength - 1
			}
			firstKey = prefixKeys[index]
		}
		sessionID = newLCPSessionID(namespace, firstKey)
	}
	group := &lcpGroup{
		key:               key,
		namespace:         namespace,
		authID:            authID,
		sessionID:         sessionID,
		parentSessionID:   parentSessionID,
		minPrefixLength:   minPrefixLength,
		isFork:            isFork,
		isCompaction:      isCompaction,
		nodeKind:          nodeKind,
		environmentDigest: envDigest,
		fingerprints:      append([]string(nil), fingerprints...),
		tailFingerprints:  tailFingerprints,
		prefixKeys:        prefixKeys,
		expiresAt:         now.Add(m.ttl),
	}
	m.addGroupLocked(group)
	return MerklePrefixBindResult{
		SessionID:       sessionID,
		ParentSessionID: parentSessionID,
		IsFork:          isFork,
		IsCompaction:    isCompaction,
		NodeKind:        nodeKind,
		AccessNumber:    group.lastAccessNumber,
	}
}

func (m *MerklePrefixMatcher) addGroupLocked(group *lcpGroup) {
	ns := m.namespaceLocked(group.namespace)
	if len(group.prefixKeys) == 0 {
		group.prefixKeys = rollingPrefixKeys(group.fingerprints)
	}
	ns.groups[group.key] = group
	for _, prefix := range group.prefixKeys {
		bucket := ns.prefixes[prefix]
		if bucket == nil {
			bucket = make(map[string]*lcpGroup)
			ns.prefixes[prefix] = bucket
		}
		bucket[group.key] = group
	}
	tails := group.tailFingerprints
	if len(tails) == 0 {
		tails = group.fingerprints
	}
	if len(tails) >= minCompactionOverlapTurns {
		tailKey := tails[len(tails)-2] + "\x00" + tails[len(tails)-1]
		if ns.tails == nil {
			ns.tails = make(map[string]map[*lcpGroup]struct{})
		}
		bucket := ns.tails[tailKey]
		if bucket == nil {
			bucket = make(map[*lcpGroup]struct{})
			ns.tails[tailKey] = bucket
		}
		bucket[group] = struct{}{}
	}
	group.lastAccessNumber = m.nextAccessNumberLocked()
	m.lruElements[group] = m.lru.PushBack(group)
	m.groupCount++
	m.prefixCount += len(group.prefixKeys)
	for m.groupCount > m.maxGroups || m.prefixCount > m.maxPrefixes {
		oldest := m.lru.Front()
		if oldest == nil {
			break
		}
		oldGroup, _ := oldest.Value.(*lcpGroup)
		if oldGroup == nil {
			m.lru.Remove(oldest)
			continue
		}
		m.removeGroupLocked(oldGroup)
	}
}

func (m *MerklePrefixMatcher) removeGroupLocked(group *lcpGroup) {
	if group == nil {
		return
	}
	ns := m.groups[group.namespace]
	if ns != nil {
		if current := ns.groups[group.key]; current == group {
			delete(ns.groups, group.key)
		}
		for _, prefix := range group.prefixKeys {
			bucket := ns.prefixes[prefix]
			if bucket == nil {
				continue
			}
			delete(bucket, group.key)
			if len(bucket) == 0 {
				delete(ns.prefixes, prefix)
			}
		}
		tails := group.tailFingerprints
		if len(tails) == 0 {
			tails = group.fingerprints
		}
		if len(tails) >= minCompactionOverlapTurns && ns.tails != nil {
			tailKey := tails[len(tails)-2] + "\x00" + tails[len(tails)-1]
			if bucket := ns.tails[tailKey]; bucket != nil {
				delete(bucket, group)
				if len(bucket) == 0 {
					delete(ns.tails, tailKey)
				}
			}
		}
		if len(ns.groups) == 0 {
			delete(m.groups, group.namespace)
		}
	}
	if element := m.lruElements[group]; element != nil {
		m.lru.Remove(element)
		delete(m.lruElements, group)
	}
	if m.groupCount > 0 {
		m.groupCount--
	}
	if m.prefixCount >= len(group.prefixKeys) {
		m.prefixCount -= len(group.prefixKeys)
	} else {
		m.prefixCount = 0
	}
}

func (m *MerklePrefixMatcher) matchLocked(namespace string, fingerprints, tailFingerprints []string, envDigest string, minPrefixLength int, now time.Time) (MerklePrefixMatch, bool) {
	ns := m.groups[namespace]
	if ns == nil || len(fingerprints) == 0 || minPrefixLength <= 0 || minPrefixLength > len(fingerprints) {
		return MerklePrefixMatch{}, false
	}
	prefixKeys := rollingPrefixKeys(fingerprints)
	low, high := minPrefixLength, len(fingerprints)
	var best *lcpGroup
	bestLength := 0
	for low <= high {
		middle := low + (high-low)/2
		candidate := newestMatchingGroup(ns.prefixes[prefixKeys[middle-1]], fingerprints[:middle], now)
		if candidate == nil {
			high = middle - 1
			continue
		}
		best = candidate
		bestLength = middle
		low = middle + 1
	}
	if best != nil {
		best.expiresAt = now.Add(m.ttl)
		best.lastAccessNumber = m.nextAccessNumberLocked()
		if element := m.lruElements[best]; element != nil {
			m.lru.MoveToBack(element)
		}
		sessionID := best.sessionID
		parentSessionID := best.parentSessionID
		isFork := false
		nodeKind := best.nodeKind
		if bestLength < len(best.fingerprints) && len(fingerprints) > bestLength {
			if compactionMatch, okCompaction := m.matchCompactionLocked(ns, namespace, fingerprints, tailFingerprints, envDigest, prefixKeys, minPrefixLength, bestLength, now); okCompaction {
				return compactionMatch, true
			}
			isFork = true
			nodeKind = "fork"
			parentSessionID = newLCPSessionID(namespace, prefixKeys[bestLength-1])
			sessionID = newLCPSessionID(namespace, prefixKeys[bestLength])
		}
		return MerklePrefixMatch{
			AuthID:          best.authID,
			SessionID:       sessionID,
			ParentSessionID: parentSessionID,
			PrefixLength:    bestLength,
			IsFork:          isFork,
			IsCompaction:    best.isCompaction && !isFork,
			NodeKind:        nodeKind,
			AccessNumber:    best.lastAccessNumber,
		}, true
	}
	return m.matchCompactionLocked(ns, namespace, fingerprints, tailFingerprints, envDigest, prefixKeys, minPrefixLength, 0, now)
}

func (m *MerklePrefixMatcher) matchCompactionLocked(ns *lcpNamespace, namespace string, fingerprints, tailFingerprints []string, envDigest string, prefixKeys []string, minPrefixLength int, bestLength int, now time.Time) (MerklePrefixMatch, bool) {
	candTail := tailFingerprints
	if len(candTail) == 0 {
		candTail = extractTailFingerprints(fingerprints)
	}
	n := len(candTail)
	if n < minCompactionOverlapTurns {
		return MerklePrefixMatch{}, false
	}
	var maxCandidates []*lcpGroup
	bestOverlap := 0
	hasOverflow := false
	for candEnd := n - 1; candEnd >= minCompactionOverlapTurns-1; candEnd-- {
		tailKey := candTail[candEnd-1] + "\x00" + candTail[candEnd]
		candidateGroups := ns.tails[tailKey]
		if len(candidateGroups) == 0 {
			continue
		}
		activeCount := 0
		for group := range candidateGroups {
			if group == nil || !now.Before(group.expiresAt) {
				delete(candidateGroups, group)
				continue
			}
			activeCount++
		}
		if len(candidateGroups) == 0 {
			delete(ns.tails, tailKey)
			continue
		}
		if activeCount > 16 {
			hasOverflow = true
			continue
		}
		for group := range candidateGroups {
			if group.environmentDigest != envDigest {
				continue
			}
			tails := group.tailFingerprints
			if len(tails) == 0 {
				tails = group.fingerprints
			}
			if len(tails) < minCompactionOverlapTurns {
				continue
			}
			overlap := calculateOverlap(candTail, tails, candEnd, len(tails)-1)
			if overlap >= minCompactionOverlapTurns && isCompactionOverlap(len(fingerprints), len(candTail), candEnd, len(group.fingerprints), len(tails), len(tails)-1, overlap, minPrefixLength, bestLength) {
				if overlap > bestOverlap {
					bestOverlap = overlap
					maxCandidates = []*lcpGroup{group}
				} else if overlap == bestOverlap {
					already := false
					for _, existing := range maxCandidates {
						if existing.sessionID == group.sessionID {
							already = true
							break
						}
					}
					if !already {
						maxCandidates = append(maxCandidates, group)
					}
				}
			}
		}
	}
	if hasOverflow || len(maxCandidates) == 0 {
		return MerklePrefixMatch{}, false
	}
	var leaves []*lcpGroup
	for _, c1 := range maxCandidates {
		isAncestor := false
		for _, c2 := range maxCandidates {
			if c1.sessionID != c2.sessionID && isAncestorSession(ns, c1.sessionID, c2.sessionID) {
				isAncestor = true
				break
			}
		}
		if !isAncestor {
			leaves = append(leaves, c1)
		}
	}
	if len(leaves) != 1 {
		return MerklePrefixMatch{}, false
	}
	best := leaves[0]
	best.expiresAt = now.Add(m.ttl)
	best.lastAccessNumber = m.nextAccessNumberLocked()
	if element := m.lruElements[best]; element != nil {
		m.lru.MoveToBack(element)
	}
	parentSessionID := best.sessionID
	seqKey := sequenceKey(fingerprints)
	sessionID := newLCPCompactionSessionID(namespace, parentSessionID, seqKey)
	return MerklePrefixMatch{
		AuthID:          best.authID,
		SessionID:       sessionID,
		ParentSessionID: parentSessionID,
		PrefixLength:    bestOverlap,
		IsFork:          false,
		IsCompaction:    true,
		NodeKind:        "compaction",
		AccessNumber:    best.lastAccessNumber,
	}, true
}

func (m *MerklePrefixMatcher) cleanupLocked(now time.Time) {
	for _, ns := range m.groups {
		var expired []*lcpGroup
		for _, group := range ns.groups {
			if !now.Before(group.expiresAt) {
				expired = append(expired, group)
			}
		}
		for _, group := range expired {
			m.removeGroupLocked(group)
		}
	}
}

func (m *MerklePrefixMatcher) nextAccessNumberLocked() uint64 {
	m.accessCounter++
	return m.accessCounter
}

func minimumAffinityPrefixLength(turns []CanonicalTurn) int {
	for index, turn := range turns {
		if canonicalRole(turn.Role) != "system" {
			return index + 1
		}
	}
	return 0
}

func rollingPrefixKeys(fingerprints []string) []string {
	keys := make([]string, 0, len(fingerprints))
	var previous [32]byte
	for index, fingerprint := range fingerprints {
		hash := sha256.New()
		_, _ = hash.Write(previous[:])
		_, _ = hash.Write([]byte("\x00"))
		_, _ = hash.Write([]byte(fingerprint))
		sum := hash.Sum(nil)
		for offset, value := range sum {
			previous[offset] = value
		}
		keys = append(keys, strconv.Itoa(index+1)+":"+hex.EncodeToString(previous[:]))
	}
	return keys
}

func sequenceKey(fingerprints []string) string {
	keys := rollingPrefixKeys(fingerprints)
	if len(keys) == 0 {
		return ""
	}
	return keys[len(keys)-1]
}

func newLCPSessionID(namespace, firstPrefix string) string {
	sum := sha256.Sum256([]byte("workbuddy2api:lcp-session:v1\x00" + namespace + "\x00" + firstPrefix))
	return "lcp:v1:" + hex.EncodeToString(sum[:])
}

func newLCPCompactionSessionID(namespace, parentSessionID, seqKey string) string {
	sum := sha256.Sum256([]byte("workbuddy2api:lcp-compaction-session:v1\x00" + namespace + "\x00" + parentSessionID + "\x00" + seqKey))
	return "lcp:v1:" + hex.EncodeToString(sum[:])
}

func newestMatchingGroup(bucket map[string]*lcpGroup, fingerprints []string, now time.Time) *lcpGroup {
	var best *lcpGroup
	for _, group := range bucket {
		if group == nil || !now.Before(group.expiresAt) || group.minPrefixLength > len(fingerprints) || len(group.fingerprints) < len(fingerprints) || !equalStrings(group.fingerprints[:len(fingerprints)], fingerprints) {
			continue
		}
		if best == nil || len(group.fingerprints) > len(best.fingerprints) ||
			(len(group.fingerprints) == len(best.fingerprints) &&
				(group.lastAccessNumber > best.lastAccessNumber ||
					(group.lastAccessNumber == best.lastAccessNumber && group.expiresAt.After(best.expiresAt)))) {
			best = group
		}
	}
	return best
}

func environmentDigest(fingerprints []string, minPrefixLength int) string {
	if minPrefixLength <= 1 || len(fingerprints) == 0 {
		return ""
	}
	count := minPrefixLength - 1
	if count > len(fingerprints) {
		count = len(fingerprints)
	}
	hash := sha256.New()
	for i := 0; i < count; i++ {
		_, _ = hash.Write([]byte(strconv.Itoa(len(fingerprints[i]))))
		_, _ = hash.Write([]byte(":"))
		_, _ = hash.Write([]byte(fingerprints[i]))
		_, _ = hash.Write([]byte("\x00"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func fallbackEnvironmentDigest(fingerprints []string, minPrefixLength int) string {
	return environmentDigest(fingerprints, minPrefixLength)
}

func extractTailFingerprints(fingerprints []string) []string {
	if len(fingerprints) == 0 {
		return nil
	}
	start := 0
	if len(fingerprints) > maxCompactionProbeWindow {
		start = len(fingerprints) - maxCompactionProbeWindow
	}
	return append([]string(nil), fingerprints[start:]...)
}

func isAncestorSession(ns *lcpNamespace, ancestorID, descendantID string) bool {
	if ns == nil || ancestorID == "" || descendantID == "" || ancestorID == descendantID {
		return false
	}
	currID := descendantID
	for depth := 0; depth < 32; depth++ {
		parentID := ""
		for _, group := range ns.groups {
			if group.sessionID == currID && group.parentSessionID != "" {
				parentID = group.parentSessionID
				break
			}
		}
		if parentID == "" {
			break
		}
		if parentID == ancestorID {
			return true
		}
		currID = parentID
	}
	return false
}

func isCompactionOverlap(fullCandLen, candTailLen, candEnd int, fullParentLen, parentTailLen, parentEnd int, overlap int, minPrefixLength int, bestLength int) bool {
	candStartInTail := candEnd - overlap + 1
	parentStart := fullParentLen - 1 - (parentTailLen - 1 - parentEnd) - overlap + 1
	allowedStart := minPrefixLength
	if bestLength+1 > allowedStart {
		allowedStart = bestLength + 1
	}
	if candStartInTail > 0 {
		candStartInFull := fullCandLen - 1 - (candTailLen - 1 - candEnd) - overlap + 1
		if candStartInFull > allowedStart {
			return false
		}
	}
	return (candEnd-overlap+1 > 0) || parentStart > 0
}

func calculateOverlap(cand, parent []string, candEnd, parentEnd int) int {
	overlap := 0
	for overlap < maxCompactionProbeWindow &&
		candEnd-overlap >= 0 &&
		parentEnd-overlap >= 0 &&
		cand[candEnd-overlap] == parent[parentEnd-overlap] {
		overlap++
	}
	return overlap
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
