package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/linguo2625469/workbuddy2api-panel/internal/livecfg"
	"github.com/linguo2625469/workbuddy2api-panel/internal/pool"
	"github.com/linguo2625469/workbuddy2api-panel/internal/scheduler"
	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// saveConfig 收到 null 键时必须真正从嵌套对象里删掉，而不是深合并保留旧值。
func TestSaveConfigDeletesNullKeys(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "config.json")
	original := []byte(`{"custom":{"a":"m1","b":"m2"},"keep":"x"}`)
	if err := os.WriteFile(fp, original, 0o600); err != nil {
		t.Fatal(err)
	}
	live := livecfg.New(livecfg.Snapshot{})
	p := pool.New("")
	up := upstream.New()
	sch := scheduler.New(scheduler.Config{})
	restart, err := saveConfig([]byte(`{"custom":{"a":null}}`), fp, live, p, up, sch, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(restart) != 0 {
		t.Fatalf("删键应热生效，不需重启: %v", restart)
	}
	saved, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(saved, &obj); err != nil {
		t.Fatal(err)
	}
	custom := obj["custom"].(map[string]any)
	if _, ok := custom["a"]; ok {
		t.Fatalf("null 键未删除: %s", saved)
	}
	if custom["b"] != "m2" || obj["keep"] != "x" {
		t.Fatalf("删除误伤兄弟键: %s", saved)
	}
}
