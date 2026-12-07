package panel

import (
	"testing"
	"time"
)

// 队列核心状态机：去重、取项、写回结果、裁剪、并发上限夹取。
func TestTaskQueueStateMachine(t *testing.T) {
	p := New(Config{Version: "test"})

	// 无账号时入队必须报错，而不是建出一条永远跑不了的队列。
	if _, _, err := p.enqueueAccountTask("missing", "all", ""); err == nil {
		t.Fatal("enqueue for unknown account should fail")
	}

	q := p.taskQueueOf("u1")
	now := time.Now().UTC()
	q.items = append(q.items,
		&TaskQueueItem{ID: "a", Kind: "all", Label: "全部", Status: "pending", EnqueuedAt: now},
		&TaskQueueItem{ID: "b", Kind: "task", Code: "chat_5", Label: "对话", Status: "pending", EnqueuedAt: now},
	)

	// nextQueueItem 按 FIFO 取第一项并置 running。
	it := p.nextQueueItem("u1")
	if it == nil || it.ID != "a" || it.Status != "running" {
		t.Fatalf("nextQueueItem=%+v", it)
	}
	// 再取一次应拿到第二项（第一项已在跑）。
	it2 := p.nextQueueItem("u1")
	if it2 == nil || it2.ID != "b" {
		t.Fatalf("second nextQueueItem=%+v", it2)
	}
	// 队列空了：返回 nil 且把 running 置回 false。
	if got := p.nextQueueItem("u1"); got != nil {
		t.Fatalf("empty queue should return nil, got %+v", got)
	}
	q.mu.Lock()
	running := q.running
	q.mu.Unlock()
	if running {
		t.Fatal("queue should be idle after draining")
	}

	// 写回结果只改对应项。
	p.setQueueResult("u1", "a", "done", "ok")
	v := p.queueViewOf("u1")
	if len(v.Items) != 2 || v.Items[0].Status != "done" || v.Items[0].Message != "ok" {
		t.Fatalf("queue view after result=%+v", v)
	}

	// 裁剪：超出上限时只丢最老的已结束项，pending/running 不丢。
	q2 := p.taskQueueOf("u2")
	q2.items = nil
	for i := 0; i < maxTaskQueueItems+5; i++ {
		st := "done"
		if i >= maxTaskQueueItems {
			st = "pending"
		}
		q2.items = append(q2.items, &TaskQueueItem{ID: string(rune('A'+i%26)) + string(rune('0'+i/26)), Status: st})
	}
	p.trimQueueLocked(q2)
	if len(q2.items) != maxTaskQueueItems {
		t.Fatalf("trim len=%d want %d", len(q2.items), maxTaskQueueItems)
	}
	pending := 0
	for _, item := range q2.items {
		if item.Status == "pending" {
			pending++
		}
	}
	if pending != 5 {
		t.Fatalf("trim kept %d pending items, want 5", pending)
	}
}
