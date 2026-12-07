package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/auth"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// prompt.fallback：关闭补一句中性英文；开启补 defaultprompt.md 全文。
func TestPromptFallbackSwitch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fallback bool
		want     string
	}{
		{"off", false, "Follow the user's instructions"},
		{"on", true, "你是一名工程助手"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			up := &upstream.Client{HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				raw, _ := io.ReadAll(r.Body)
				body = raw
				// 出站 ≥1KB 会 gzip（官方客户端形态）：断言前先解压。
				if r.Header.Get("Content-Encoding") == "gzip" {
					if zr, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
						body, _ = io.ReadAll(zr)
						zr.Close()
					}
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader(sseOK))}, nil
			})}, ChatBaseCN: "https://fake.example"}
			p := testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at1", ExpiresAt: 9999999999})
			h := NewHandler(Config{Pool: p, Upstream: up, PromptMode: "passthrough", PromptFallback: tc.fallback})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
				strings.NewReader(`{"model":"glm-5.2","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
			if rec.Code != 200 {
				t.Fatalf("code=%d body=%s", rec.Code, rec.Body)
			}
			if !strings.Contains(string(body), tc.want) {
				t.Fatalf("出站 system 未包含 %q：%s", tc.want, body)
			}
		})
	}
}
