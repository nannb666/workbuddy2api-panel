package server

import (
	"bytes"
	"compress/gzip"
	"testing"
)

// 入站 gzip 请求体必须被解压成原始 JSON，否则会被当成压缩字节转发给上游
// （11101 invalid character / unexpected EOF）。
func TestDecodeRequestBodyGzip(t *testing.T) {
	plain := []byte(`{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":"hi"}]}`)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := decodeRequestBody(buf.Bytes(), "gzip", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("decoded=%q want %q", got, plain)
	}
	// identity / 未知编码原样返回。
	if out, err := decodeRequestBody(plain, "", 1<<20); err != nil || !bytes.Equal(out, plain) {
		t.Fatalf("identity decode=%q err=%v", out, err)
	}
	// 解压炸弹受 limit 约束（读满 limit+1 即停，调用方按 TooLarge 处理）。
	big := bytes.Repeat([]byte("a"), 4096)
	buf.Reset()
	zw = gzip.NewWriter(&buf)
	_, _ = zw.Write(big)
	_ = zw.Close()
	out, err := decodeRequestBody(buf.Bytes(), "gzip", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1025 {
		t.Fatalf("limit 未生效：len=%d want 1025", len(out))
	}
}
