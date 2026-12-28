package panel

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestAppJSDiffConfigDeletesRemovedKeys 验证配置表单删除行后生成的 payload
// 用 null 标出被删除的键，避免后端深合并把旧值留回来。
func TestAppJSDiffConfigDeletesRemovedKeys(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; config diff test skipped")
	}
	script := `const fs = require('fs');
const vm = require('vm');
const src = fs.readFileSync(process.argv[2], 'utf8');
const start = src.indexOf('function diffConfigValue(');
const end = src.indexOf('const RESTART_FIELD_LABEL', start);
if (start < 0 || end < 0) throw new Error('diffConfigValue region not found');
const ctx = { JSON };
vm.createContext(ctx);
vm.runInContext(src.slice(start, end) + '\nthis.diffConfigValue = diffConfigValue;', ctx);
const base = { models: { model_mapping: { a: 'm1', b: 'm2' }, bare_ids: true }, api_key: 'k' };
const cur = { models: { model_mapping: { b: 'm2' }, bare_ids: true }, api_key: 'k' };
process.stdout.write(JSON.stringify(ctx.diffConfigValue(cur, base)));`
	f, err := os.CreateTemp(t.TempDir(), "cfgdiff-*.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(script); err != nil {
		t.Fatal(err)
	}
	f.Close()
	out, err := exec.Command(node, f.Name(), "app.js").CombinedOutput()
	if err != nil {
		t.Fatalf("diffConfigValue node test failed: %v\n%s", err, out)
	}
	want := `{"models":{"model_mapping":{"a":null}}}`
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("diff=%s want %s", strings.TrimSpace(string(out)), want)
	}
}
