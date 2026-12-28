// taskqueue.go 手动任务队列：每个账号一条 FIFO。
//
// 背景：原来"一键完成"走同步 HTTP（最长 5 分钟），一个账号跑着时再点其它账号，
// 要么被 per-account 锁 409，要么前端只能干等。改成队列后：
//   - 点击即入队（202 立即返回），账号内串行、账号间并发（默认 3，可调 1-4）；
//   - 同一账号同一动作重复点击只保留一条（去重）；
//   - 队列只在内存，进程重启即清空（未开始的项不会续跑）；
//   - 执行仍复用 runAutoAll / runGrowthQueued，与原来的动作、回读、领奖完全一致。
package panel

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
)

// TaskQueueItem 队列里的一项。Kind=all 表示"一键做全部"，task 表示单个任务。
type TaskQueueItem struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // all | task
	Code    string `json:"code,omitempty"`
	Label   string `json:"label"`
	Status  string `json:"status"` // pending | running | done | error | skipped
	Message string `json:"message,omitempty"`
	// JobID 非空表示这一项来自后台作业（task-jobs.json 的记录），执行前后要回写作业状态。
	JobID      string     `json:"-"`
	EnqueuedAt time.Time  `json:"enqueued_at"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// accountTaskQueue 单账号队列。items 只增不删（超出上限时裁掉最老的已结束项）。
type accountTaskQueue struct {
	mu      sync.Mutex
	items   []*TaskQueueItem
	running bool
}

// maxTaskQueueItems 每账号保留的队列条数上限（含已结束的历史项）。
const maxTaskQueueItems = 40

// taskQueueView 单账号队列的对外视图。
type taskQueueView struct {
	UID       string          `json:"uid"`
	Nickname  string          `json:"nickname"`
	Running   bool            `json:"running"`
	Pending   int             `json:"pending"`
	Items     []TaskQueueItem `json:"items"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// tqInitLocked 惰性初始化队列管理器（调用方需已持 p.tqMu）。
func (p *Panel) tqInitLocked() {
	if p.tqQueues == nil {
		p.tqQueues = map[string]*accountTaskQueue{}
		p.tqConc = 3
		p.tqCond = sync.NewCond(&p.tqMu)
	}
}

// taskQueueOf 取（或创建）账号队列。
func (p *Panel) taskQueueOf(uid string) *accountTaskQueue {
	p.tqMu.Lock()
	defer p.tqMu.Unlock()
	p.tqInitLocked()
	q := p.tqQueues[uid]
	if q == nil {
		q = &accountTaskQueue{}
		p.tqQueues[uid] = q
	}
	return q
}

// enqueueAccountTask 入队。返回 (item, 前面还有几项待执行, error)。
// 同账号同 kind+code 已在排队/执行时直接返回现有项（去重，position=0）。
func (p *Panel) enqueueAccountTask(uid, kind, code string) (TaskQueueItem, int, error) {
	if p.cfg.Pool == nil {
		return TaskQueueItem{}, 0, errTaskJobAccount
	}
	a := p.cfg.Pool.AuthByUID(uid)
	if a == nil {
		return TaskQueueItem{}, 0, errTaskJobAccount
	}
	if a.IsGlobal() {
		return TaskQueueItem{}, 0, errTaskJobGlobal
	}
	if !a.SupportsPersonalGrowth() {
		return TaskQueueItem{}, 0, errTaskJobNoGrowth
	}
	label := "一键做全部可自动任务"
	switch kind {
	case "all":
	case "task":
		act := autoActionFor(code)
		if act == nil {
			return TaskQueueItem{}, 0, fmt.Errorf("任务 %s 没有自动动作", code)
		}
		label = "任务 " + act.TaskCode
		if act.Desc != "" {
			label = act.Desc
		}
	default:
		return TaskQueueItem{}, 0, fmt.Errorf("未知队列类型 %q", kind)
	}

	q := p.taskQueueOf(uid)
	q.mu.Lock()
	// 去重：同一动作已在排队/执行中就直接返回它。
	for _, it := range q.items {
		if it.Kind == kind && it.Code == code && (it.Status == "pending" || it.Status == "running") {
			cp := *it
			q.mu.Unlock()
			return cp, 0, nil
		}
	}
	id, err := newTaskJobID()
	if err != nil {
		q.mu.Unlock()
		return TaskQueueItem{}, 0, fmt.Errorf("create queue id: %w", err)
	}
	now := time.Now().UTC()
	item := &TaskQueueItem{
		ID: id, Kind: kind, Code: code, Label: label,
		Status: "pending", EnqueuedAt: now,
	}
	q.items = append(q.items, item)
	pending := 0
	for _, it := range q.items {
		if it.Status == "pending" {
			pending++
		}
	}
	start := !q.running
	if start {
		q.running = true
	}
	p.trimQueueLocked(q)
	q.mu.Unlock()

	if start {
		go p.runAccountTaskQueue(uid)
	}
	return *item, pending - 1, nil
}

// enqueueAccountTaskJob 后台作业入队（不去重：作业每次都是新的一轮）。
func (p *Panel) enqueueAccountTaskJob(uid, jobID string) error {
	if p.cfg.Pool == nil || p.cfg.Pool.AuthByUID(uid) == nil {
		return errTaskJobAccount
	}
	id, err := newTaskJobID()
	if err != nil {
		return err
	}
	q := p.taskQueueOf(uid)
	q.mu.Lock()
	q.items = append(q.items, &TaskQueueItem{
		ID: id, Kind: "all", Label: "后台作业：一键做全部", Status: "pending",
		EnqueuedAt: time.Now().UTC(), JobID: jobID,
	})
	start := !q.running
	if start {
		q.running = true
	}
	p.trimQueueLocked(q)
	q.mu.Unlock()
	if start {
		go p.runAccountTaskQueue(uid)
	}
	return nil
}

// markTaskJobRunning / finishTaskJob 把队列执行进度回写到作业记录。
func (p *Panel) markTaskJobRunning(uid, jobID string) {
	if m := p.getTaskJobManager(); m != nil {
		m.setRunning(uid, jobID)
	}
}

func (p *Panel) finishTaskJob(uid, jobID, status, msg string) {
	if m := p.getTaskJobManager(); m != nil {
		m.finish(uid, jobID, status, msg)
	}
}

// trimQueueLocked 裁掉超出上限的最老已结束项（pending/running 永不裁）。
func (p *Panel) trimQueueLocked(q *accountTaskQueue) {
	if len(q.items) <= maxTaskQueueItems {
		return
	}
	keep := make([]*TaskQueueItem, 0, maxTaskQueueItems)
	drop := len(q.items) - maxTaskQueueItems
	for _, it := range q.items {
		if drop > 0 && it.Status != "pending" && it.Status != "running" {
			drop--
			continue
		}
		keep = append(keep, it)
	}
	q.items = keep
}

// tqAcquire/tqRelease 账号间并发闸门（默认 3，可调 1-4）。
func (p *Panel) tqAcquire() {
	p.tqMu.Lock()
	p.tqInitLocked()
	for p.tqActive >= p.tqConc {
		p.tqCond.Wait()
	}
	p.tqActive++
	p.tqMu.Unlock()
}

func (p *Panel) tqRelease() {
	p.tqMu.Lock()
	p.tqActive--
	if p.tqCond != nil {
		p.tqCond.Signal()
	}
	p.tqMu.Unlock()
}

// nextQueueItem 取该账号下一个待执行项并置为 running；没有则把 running 置回 false。
func (p *Panel) nextQueueItem(uid string) *TaskQueueItem {
	q := p.taskQueueOf(uid)
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, it := range q.items {
		if it.Status == "pending" {
			now := time.Now().UTC()
			it.Status = "running"
			it.StartedAt = &now
			cp := *it
			return &cp
		}
	}
	q.running = false
	return nil
}

// setQueueResult 写回单项执行结果。
func (p *Panel) setQueueResult(uid, id, status, msg string) {
	q := p.taskQueueOf(uid)
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now().UTC()
	for _, it := range q.items {
		if it.ID == id {
			it.Status = status
			it.Message = msg
			it.FinishedAt = &now
			return
		}
	}
}

// runAccountTaskQueue 单账号 worker：依次执行队列，空则退出。
func (p *Panel) runAccountTaskQueue(uid string) {
	p.tqAcquire()
	defer p.tqRelease()
	for {
		item := p.nextQueueItem(uid)
		if item == nil {
			return
		}
		a := p.cfg.Pool.AuthByUID(uid)
		if a == nil {
			p.setQueueResult(uid, item.ID, "error", "账号已不存在")
			continue
		}
		// 与单任务/一键完成共用同一把账号锁：阻塞等待而不是跳过，
		// 保证"排队"语义（前面的同步动作跑完自动接着跑）。
		if item.JobID != "" {
			p.markTaskJobRunning(uid, item.JobID)
		}
		p.lockAccount(uid)
		status, msg := p.execQueueItem(a, item)
		// 单项任务失败自动重试 1 次（间隔 5 秒）。「全部」不整轮重试，避免重复消耗配额。
		if status == "error" && item.Kind == "task" {
			time.Sleep(5 * time.Second)
			if st2, msg2 := p.execQueueItem(a, item); st2 == "done" {
				status, msg = "done", msg2+"（重试后成功）"
			} else {
				status, msg = "error", msg+"；重试仍失败："+msg2
			}
		}
		p.unlockAccount(uid)
		p.setQueueResult(uid, item.ID, status, msg)
		if item.JobID != "" {
			p.finishTaskJob(uid, item.JobID, status, msg)
		}
	}
}

// execQueueItem 执行单个队列项：all=跑整轮自动任务，task=跑单项。
func (p *Panel) execQueueItem(a *auth.Auth, item *TaskQueueItem) (string, string) {
	if item.Kind == "all" {
		results := p.runAutoAll(a)
		okN, errN := 0, 0
		for _, r := range results {
			switch r["status"] {
			case "done":
				okN++
			case "error":
				errN++
			}
		}
		if okN == 0 && errN > 0 {
			return "error", fmt.Sprintf("完成 %d 项，失败 %d 项", okN, errN)
		}
		return "done", fmt.Sprintf("完成 %d 项，失败 %d 项", okN, errN)
	}
	msg, err := p.runGrowthQueued(a, item.Code)
	if err != nil {
		return "error", err.Error()
	}
	return "done", msg
}

// queueViewOf 组装单账号队列视图（按入队顺序，最新的排在后面）。
func (p *Panel) queueViewOf(uid string) taskQueueView {
	v := taskQueueView{UID: uid, Items: []TaskQueueItem{}}
	if p.cfg.Pool != nil {
		if a := p.cfg.Pool.AuthByUID(uid); a != nil {
			v.Nickname = a.Nickname
		}
	}
	q := p.taskQueueOf(uid)
	q.mu.Lock()
	v.Running = q.running
	for _, it := range q.items {
		if it.Status == "pending" {
			v.Pending++
		}
		v.Items = append(v.Items, *it)
	}
	q.mu.Unlock()
	v.UpdatedAt = time.Now().UTC()
	return v
}

// ---------------------------------------------------------------------------
// HTTP 接口
// ---------------------------------------------------------------------------

// taskQueueAccountHandler GET 该账号队列 / POST 入队 / DELETE 清空排队。
func (p *Panel) taskQueueAccountHandler(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queue": p.queueViewOf(uid)})
	case http.MethodDelete:
		q := p.taskQueueOf(uid)
		q.mu.Lock()
		keep := q.items[:0]
		for _, it := range q.items {
			if it.Status == "pending" {
				continue // 丢弃未开始的
			}
			keep = append(keep, it)
		}
		q.items = keep
		q.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "queue": p.queueViewOf(uid)})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// taskQueueEnqueueHandler POST /panel/api/accounts/{uid}/tasks/queue
// body: {"kind":"all"} 或 {"kind":"task","code":"xxx"}
func (p *Panel) taskQueueEnqueueHandler(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	var body struct {
		Kind string `json:"kind"`
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "parse body: "+err.Error())
		return
	}
	if body.Kind == "" {
		body.Kind = "all"
	}
	item, pos, err := p.enqueueAccountTask(uid, body.Kind, body.Code)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true, "item": item, "position": pos, "queue": p.queueViewOf(uid),
	})
}

// taskQueuesHandler GET 全部账号队列摘要（任务中心用）。
func (p *Panel) taskQueuesHandler(w http.ResponseWriter, r *http.Request) {
	var uids []string
	if p.cfg.Pool != nil {
		for _, st := range p.cfg.Pool.List() {
			uids = append(uids, st.UID)
		}
	}
	out := make([]taskQueueView, 0, len(uids))
	for _, uid := range uids {
		v := p.queueViewOf(uid)
		if len(v.Items) == 0 && !v.Running {
			continue // 没排过队的账号不显示
		}
		out = append(out, v)
	}
	p.tqMu.Lock()
	p.tqInitLocked()
	conc, active := p.tqConc, p.tqActive
	p.tqMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "queues": out, "concurrency": conc, "active": active,
	})
}

// taskQueuesEnqueueAllHandler POST 给所有可跑账号各入队一个"全部"。
func (p *Panel) taskQueuesEnqueueAllHandler(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Pool == nil {
		writeErr(w, http.StatusNotImplemented, "pool not available")
		return
	}
	queued, skipped := 0, 0
	var errs []string
	for _, st := range p.cfg.Pool.List() {
		a := p.cfg.Pool.AuthByUID(st.UID)
		if a == nil || a.IsGlobal() || !a.SupportsPersonalGrowth() || st.Disabled {
			skipped++
			continue
		}
		if _, _, err := p.enqueueAccountTask(st.UID, "all", ""); err != nil {
			skipped++
			errs = append(errs, st.UID+": "+err.Error())
			continue
		}
		queued++
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true, "queued": queued, "skipped": skipped, "errors": errs,
	})
}

// taskQueuesEnqueueSelectedHandler POST {"uids":[...]} 只给选中的账号各入队一个"全部"。
func (p *Panel) taskQueuesEnqueueSelectedHandler(w http.ResponseWriter, r *http.Request) {
	if p.cfg.Pool == nil {
		writeErr(w, http.StatusNotImplemented, "pool not available")
		return
	}
	var body struct {
		UIDs []string `json:"uids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "parse body: "+err.Error())
		return
	}
	if len(body.UIDs) == 0 {
		writeErr(w, http.StatusBadRequest, "uids required")
		return
	}
	queued, skipped := 0, 0
	var errs []string
	seen := map[string]bool{}
	for _, uid := range body.UIDs {
		if uid == "" || seen[uid] {
			continue
		}
		seen[uid] = true
		st, ok := p.cfg.Pool.Status(uid)
		a := p.cfg.Pool.AuthByUID(uid)
		if a == nil || !ok || st.Disabled || a.IsGlobal() || !a.SupportsPersonalGrowth() {
			skipped++
			continue
		}
		if _, _, err := p.enqueueAccountTask(uid, "all", ""); err != nil {
			skipped++
			errs = append(errs, uid+": "+err.Error())
			continue
		}
		queued++
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true, "queued": queued, "skipped": skipped, "errors": errs,
	})
}

// taskQueuesConcurrencyHandler POST {"concurrency":1-4} 调整账号间并发。
func (p *Panel) taskQueuesConcurrencyHandler(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Concurrency int `json:"concurrency"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "parse body: "+err.Error())
		return
	}
	if body.Concurrency < 1 {
		body.Concurrency = 1
	}
	if body.Concurrency > 4 {
		body.Concurrency = 4
	}
	p.tqMu.Lock()
	p.tqInitLocked()
	p.tqConc = body.Concurrency
	if p.tqCond != nil {
		p.tqCond.Broadcast() // 调大并发时唤醒等待中的 worker
	}
	p.tqMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "concurrency": body.Concurrency})
}
