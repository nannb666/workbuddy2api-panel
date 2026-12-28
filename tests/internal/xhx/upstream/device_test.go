package upstream

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/xhx/auth"
)

func TestBindDevicePersistsClientDeviceID(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/devices_current_bind") {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("X-Client-Device-ID") == "" {
			t.Error("missing X-Client-Device-ID")
		}
		gotBody = r.Method
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"device_id":"dev-bound","trusted_device":true}}`))
	}))
	defer srv.Close()
	c := New()
	c.SetAgentHosts(srv.URL, srv.URL)
	a := &auth.Auth{Data: auth.Data{AccessToken: "at", UID: "u1"}}
	if _, err := c.BindDevice(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if a.ClientDeviceID == "" || a.DeviceBound != "bound" {
		t.Fatalf("not persisted: %+v", a.Data)
	}
	if gotBody != http.MethodPost {
		t.Fatalf("method=%s", gotBody)
	}
}

func TestChatIdentityHeadersUseHubShape(t *testing.T) {
	c := New()
	req := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", nil)
	a := &auth.Auth{Data: auth.Data{UID: "u1", ClientDeviceID: "dev-1"}}
	body := []byte(`{"model":"raccoon-x","messages":[{"role":"user","content":"hi"}]}`)
	c.applyChatIdentityHeaders(req, a, body)
	if req.Header.Get("X-Stainless-Package-Version") != "2.8.0" {
		t.Errorf("missing stainless header")
	}
	if req.Header.Get("X-RACCOON-Session-ID") == "" || req.Header.Get("X-RACCOON-Turn-ID") == "" {
		t.Errorf("missing session headers")
	}
	if req.Header.Get("X-Client-Device-ID") != "" {
		t.Errorf("chat device id should default off")
	}
	c.SetChatSendDeviceID(true)
	req2 := httptest.NewRequest(http.MethodPost, "http://example.com/v1/chat/completions", nil)
	c.applyChatIdentityHeaders(req2, a, body)
	if req2.Header.Get("X-Client-Device-ID") != "dev-1" {
		t.Errorf("chat device id switch did not take effect")
	}
}
