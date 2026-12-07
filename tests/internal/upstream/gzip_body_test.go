package upstream

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"testing"
)

// gzipRequestBody 必须把 GetBody 一起换成压缩后的读副本。
//
// 复现 12-07 线上 11101 "Unmarshal chat params failed: unexpected EOF"：
// Transport 在 idle 连接失效时会用 GetBody 重放 POST；此前 GetBody 仍指向未压缩
// 原文，重放会发出「未压缩 body + gzip 头 + 压缩长度」，上游按压缩流解析即 EOF。
func TestGzipRequestBodyReplayConsistent(t *testing.T) {
	body := bytes.Repeat([]byte(`{"messages":[{"role":"user","content":"hi"}]}`), 64)
	req, err := http.NewRequest("POST", "https://example.com/v2/chat/completions", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	gzipRequestBody(req)

	if got := req.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding=%q", got)
	}
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(sent)) != req.ContentLength {
		t.Fatalf("ContentLength=%d actual=%d", req.ContentLength, len(sent))
	}
	// 重放路径（Transport 调 GetBody）：字节必须与首次发送完全一致。
	replay, err := req.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	again, err := io.ReadAll(replay)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, again) {
		t.Fatalf("GetBody 返回的不是压缩后字节：len sent=%d replay=%d", len(sent), len(again))
	}
	// 两次都能 gunzip 回原文。
	for i, raw := range [][]byte{sent, again} {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("#%d gzip.NewReader: %v", i, err)
		}
		plain, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("#%d gunzip: %v", i, err)
		}
		if !bytes.Equal(plain, body) {
			t.Fatalf("#%d 解压结果与原文不一致", i)
		}
	}
}

// 超过 gzipBodyMax 的请求体必须跳过压缩、原样完整发送。
// 旧实现 LimitReader(8MB) 截断后仍 gzip，>8MB 的 DSH 长会话会发半截 JSON，
// 上游 11101 "Unmarshal chat params failed: unexpected EOF"。
func TestGzipRequestBodyLargeSkipsGzip(t *testing.T) {
	big := bytes.Repeat([]byte("a"), gzipBodyMax+1024)
	req, err := http.NewRequest("POST", "https://example.com/v2/chat/completions", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	gzipRequestBody(req)
	if got := req.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("超大 body 不应压缩，Content-Encoding=%q", got)
	}
	sent, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, big) {
		t.Fatalf("body 被截断：sent=%d want=%d", len(sent), len(big))
	}
	if int64(len(sent)) != req.ContentLength {
		t.Fatalf("ContentLength=%d actual=%d", req.ContentLength, len(sent))
	}
}
