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

// SaveConfig 收到 null 键时必须真正从配置里删掉，而不是深合并留着旧值
// （面板模型映射删行、清空对象子键都依赖这个语义）。
func TestSaveConfigDeletesNullKeysAndHotApplies(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "config.json")
	original := []byte(`{"models":{"bare_ids":true,"xhx_strip_sn":true,"preferred_sources":["xhx","cn","global"],"model_mapping":{"a":"m1","b":"m2"}},"custom":"keep"}`)
	if err := os.WriteFile(fp, original, 0o600); err != nil {
		t.Fatal(err)
	}
	live := livecfg.New(livecfg.Snapshot{})
	p := pool.New("")
	up := upstream.New()
	sch := scheduler.New(scheduler.Config{})
	restart, err := saveConfig([]byte(`{"models":{"model_mapping":{"a":null}}}`), fp, live, p, up, sch, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(restart) != 0 {
		t.Fatalf("模型映射删除应热生效，不需重启: %v", restart)
	}
	saved, err := os.ReadFile(fp)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(saved, &obj); err != nil {
		t.Fatal(err)
	}
	models := obj["models"].(map[string]any)
	mapping := models["model_mapping"].(map[string]any)
	if _, ok := mapping["a"]; ok {
		t.Fatalf("null 键未删除: %s", saved)
	}
	if mapping["b"] != "m2" || obj["custom"] != "keep" {
		t.Fatalf("删除误伤兄弟键: %s", saved)
	}
	if _, ok := live.Load().ModelMapping["a"]; ok {
		t.Fatalf("热配置未同步删除: %+v", live.Load().ModelMapping)
	}
	if live.Load().ModelMapping["b"] != "m2" {
		t.Fatalf("热配置丢失兄弟键: %+v", live.Load().ModelMapping)
	}
}
