package server

import (
	"math"
	"testing"
	"time"
)

// tokensPerSecond 对齐 sub2api：输出 TPS = output_tokens ÷ 总耗时（含首字等待）。
// 首字等待由 ttfb 字段独立展示，不再从 TPS 分母中扣除。
func TestTokensPerSecond(t *testing.T) {
	cases := []struct {
		name   string
		tokens int64
		total  time.Duration
		want   float64
		wantOk bool
	}{
		{"100 token / 2s", 100, 2 * time.Second, 50, true},
		{"101 token / 3s", 101, 3 * time.Second, 33.6667, true},
		{"零 token 但有效耗时", 0, time.Second, 0, true},
		{"token 为负哨兵（观测缺失）", -1, time.Second, 0, false},
		{"零耗时", 10, 0, 0, false},
	}
	for _, c := range cases {
		got, ok := tokensPerSecond(c.tokens, c.total)
		if ok != c.wantOk {
			t.Errorf("%s: ok=%v want %v", c.name, ok, c.wantOk)
			continue
		}
		if !ok {
			continue
		}
		if math.Abs(got-c.want) > 0.01 {
			t.Errorf("%s: got %.4f want %.4f", c.name, got, c.want)
		}
	}
}

// 总耗时不因首字等待而扣减：与 sub2api 的总耗时口径一致。
func TestTokensPerSecondUsesTotalDuration(t *testing.T) {
	const tok = 200
	total := 2 * time.Second
	got, ok := tokensPerSecond(tok, total)
	if !ok || math.Abs(got-100) > 0.01 {
		t.Fatalf("tokensPerSecond = %.2f, %v; want 100, true", got, ok)
	}
}
