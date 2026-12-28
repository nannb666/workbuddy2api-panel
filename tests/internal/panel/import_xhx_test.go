package panel

import "testing"

func TestParseXHXAgent2APIAccount(t *testing.T) {
	raw := []byte(`{"format":"agent2api-account","accessToken":"eyJhbGciOiJIUzI1NiJ9.eyJleHAiOjE4MDA5OTM1NTN9.x","expiresAt":1800993553000,"name":"RaccoonZoey","pluginPublic":{"userId":"8890571","uid":"pu-01a2b915"},"pluginSecret":{"accessToken":"","refreshToken":"","expiresAt":1800993553000}}`)
	e, err := parseImportItem(raw)
	if err != nil {
		t.Fatal(err)
	}
	if e.xhx == nil || e.xhx.UID != "8890571" || e.xhx.Nickname != "RaccoonZoey" {
		t.Fatalf("entry = %+v", e.xhx)
	}
	if e.uid() != "8890571" || e.xhx.ExpiresAt != 1800993553000 {
		t.Fatalf("uid/expires = %q %d", e.uid(), e.xhx.ExpiresAt)
	}
}
