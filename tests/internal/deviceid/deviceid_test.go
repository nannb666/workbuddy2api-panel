package deviceid

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadOrCreatePersistsStableIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-id")
	a, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.DeviceID) != 36 || a.DeviceName != DefaultDeviceName {
		t.Fatalf("identity=%+v", a)
	}
	b, err := LoadOrCreate(path)
	if err != nil {
		t.Fatal(err)
	}
	if b.DeviceID != a.DeviceID || b.DeviceName != a.DeviceName {
		t.Fatalf("second load changed identity: %+v vs %+v", a, b)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil || m["device_id"] != a.DeviceID || m["device_name"] != a.DeviceName {
		t.Fatalf("file content=%s err=%v", raw, err)
	}
}

func TestLoadOrCreateRejectsInvalidID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "device-id")
	if err := os.WriteFile(path, []byte(`{"device_id":"bad id","device_name":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(path); err == nil {
		t.Fatal("invalid device_id accepted")
	}
}
