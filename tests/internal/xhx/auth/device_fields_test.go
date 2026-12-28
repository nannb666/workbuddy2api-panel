package auth

import (
	"path/filepath"
	"testing"
)

func TestDeviceFieldsPersistRoundtrip(t *testing.T) {
	dir := t.TempDir()
	a := &Auth{Data: Data{AccessToken: "tok", UID: "u1", ClientDeviceID: "dev-1", DeviceBound: "bound", DeviceBoundAt: "2026-12-28T00:00:00Z"}}
	a.FilePath = filepath.Join(dir, "u1.json")
	if err := a.SaveAtomic(); err != nil {
		t.Fatal(err)
	}
	got, err := LoadDir(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("LoadDir: %v len=%d", err, len(got))
	}
	if got[0].ClientDeviceID != "dev-1" || got[0].DeviceBound != "bound" || got[0].DeviceBoundAt == "" {
		t.Fatalf("device fields lost: %+v", got[0].Data)
	}
}
