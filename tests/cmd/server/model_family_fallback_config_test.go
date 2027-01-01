// model_family_fallback_config_test.go pool.model_family_fallback 配置测试：
// 默认关闭（零回归），文件显式 true 才启用。
package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModelFamilyFallbackDefaultOff(t *testing.T) {
	c := Default()
	if err := c.normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if c.Pool.ModelFamilyFallback {
		t.Error("model_family_fallback 缺省必须为 false（默认关闭）")
	}
}

func TestModelFamilyFallbackParsedFromFile(t *testing.T) {
	fp := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(fp, []byte(`{"pool":{"model_family_fallback":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(fp)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Pool.ModelFamilyFallback {
		t.Error("model_family_fallback=true 未生效")
	}
}
