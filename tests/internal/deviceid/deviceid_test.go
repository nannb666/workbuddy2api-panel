package deviceid

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreGetOrCreatePersistsPerAccount(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	a, err := s.GetOrCreate("uid-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.DeviceID) != 36 || a.DeviceName != DefaultDeviceName {
		t.Fatalf("identity=%+v", a)
	}
	b, err := s.GetOrCreate("uid-1")
	if err != nil || b.DeviceID != a.DeviceID {
		t.Fatalf("second load changed: %+v vs %+v err=%v", b, a, err)
	}
	c, err := s.GetOrCreate("uid-2")
	if err != nil || c.DeviceID == a.DeviceID {
		t.Fatalf("per-account ids should differ: %+v vs %+v err=%v", c, a, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "uid-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if json.Unmarshal(raw, &m) != nil || m["device_id"] != a.DeviceID {
		t.Fatalf("file content=%s", raw)
	}
}

func TestStoreSetAndRemove(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	dev, _ := NewIdentity()
	if err := s.Set("uid-1", dev); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("uid-1")
	if err != nil || got == nil || got.DeviceID != dev.DeviceID {
		t.Fatalf("get after set: %+v err=%v", got, err)
	}
	if err := s.Remove("uid-1"); err != nil {
		t.Fatal(err)
	}
	got, err = s.Get("uid-1")
	if err != nil || got != nil {
		t.Fatalf("after remove: %+v err=%v", got, err)
	}
	if _, err := s.GetOrCreate("../evil"); err == nil {
		t.Fatal("path traversal uid accepted")
	}
}
