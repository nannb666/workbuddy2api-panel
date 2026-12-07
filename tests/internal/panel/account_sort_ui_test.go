package panel

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestAccountSortHelpers 用 node + vm 直接执行 app.js 里抽出来的三个纯函数：
//   - nextAccSort：三态循环 降序 → 升序 → 取消
//   - normalizeAccSort：未知列键/非法方向回落默认顺序
//   - proxyOptionLabel：固定代理选项文案「固定：德国 http(1)」
//
// 从源码切片而不是复制实现，避免以后改 app.js 时测试变成"永远通过"的死代码。
func TestAccountSortHelpers(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed; JS helper test skipped")
	}
	harness := `const fs = require('fs');
const vm = require('vm');
const src = fs.readFileSync(process.argv[2], 'utf8');
function cut(name) {
  const start = src.indexOf('function ' + name + '(');
  if (start < 0) throw new Error(name + ' not found in app.js');
  const end = src.indexOf('\n}', start);
  if (end < 0) throw new Error(name + ' body not terminated');
  return src.slice(start, end + 2);
}
const code = [
  'const ACC_SORT_KEYS = { name: 1, credits: 1, ratio: 1, success: 1, priority: 1, concurrency: 1, requests: 1, tokens: 1, last_success: 1 };',
  cut('nextAccSort'),
  cut('normalizeAccSort'),
  cut('proxyBoundCount'),
  cut('proxyOptionLabel'),
  'this.nextAccSort = nextAccSort; this.normalizeAccSort = normalizeAccSort; this.proxyOptionLabel = proxyOptionLabel;',
].join('\n');

// 代理绑定桩：a 被 2 个号固定绑定、b 被 1 个号绑定、c 无人绑定。
const snapshot = { proxies: [], bindings: {
  u1: { mode: 'fixed', proxy_id: 'a' },
  u2: { mode: 'fixed', proxy_id: 'a' },
  u3: { mode: 'fixed', proxy_id: 'b' },
  u4: { mode: 'random' },
  u5: { mode: 'direct' },
} };
const sandbox = { proxySnapshot: () => snapshot };
vm.createContext(sandbox);
vm.runInContext(code, sandbox);

function eq(got, want, label) {
  const g = JSON.stringify(got), w = JSON.stringify(want);
  if (g !== w) { console.log('FAIL ' + label + ': got ' + g + ' want ' + w); throw new Error(label); }
}

// 三态循环：第一次降序，第二次升序，第三次取消。
eq(sandbox.nextAccSort({ key: '', dir: 0 }, 'credits'), { key: 'credits', dir: -1 }, 'first click desc');
eq(sandbox.nextAccSort({ key: 'credits', dir: -1 }, 'credits'), { key: 'credits', dir: 1 }, 'second click asc');
eq(sandbox.nextAccSort({ key: 'credits', dir: 1 }, 'credits'), { key: '', dir: 0 }, 'third click cancel');
// 换列直接回到降序，不继承上一列的方向。
eq(sandbox.nextAccSort({ key: 'credits', dir: 1 }, 'tokens'), { key: 'tokens', dir: -1 }, 'switch column resets desc');
// 取消之后再点同一列，重新从降序开始。
eq(sandbox.nextAccSort({ key: '', dir: 0 }, 'tokens'), { key: 'tokens', dir: -1 }, 'after cancel restarts desc');

// 白名单与方向归一。
eq(sandbox.normalizeAccSort({ key: 'group', dir: -1 }), { key: 'credits', dir: -1 }, 'unknown key');
eq(sandbox.normalizeAccSort({ key: '', dir: 1 }), { key: 'credits', dir: -1 }, 'empty key');
eq(sandbox.normalizeAccSort({ key: 'ratio', dir: 7 }), { key: 'ratio', dir: -1 }, 'bad dir -> desc');
eq(sandbox.normalizeAccSort({ key: 'last_success', dir: 1 }), { key: 'last_success', dir: 1 }, 'asc kept');
eq(sandbox.normalizeAccSort(null), { key: 'credits', dir: -1 }, 'null');

// 固定代理文案：名称 + 协议 + (已用账号数)。
eq(sandbox.proxyOptionLabel({ id: 'a', name: '德国', protocol: 'http' }, 'a', true), '固定：德国 http(2)', 'label with count');
eq(sandbox.proxyOptionLabel({ id: 'c', name: '意大利', protocol: 'http' }, 'c', true), '固定：意大利 http(0)', 'label zero count');
eq(sandbox.proxyOptionLabel({ id: 'a', name: '德国', protocol: 'http' }, 'a', false), '固定：德国 http', 'label no count');
eq(sandbox.proxyOptionLabel({ id: 'x', url: 'socks5://1.2.3.4:1080' }, 'x', true), '固定：socks5://1.2.3.4:1080(0)', 'label fallback url');
console.log('SORT HELPERS OK');
`
	hf, err := os.CreateTemp(t.TempDir(), "accsort-*.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hf.WriteString(harness); err != nil {
		t.Fatal(err)
	}
	_ = hf.Close()
	out, err := exec.Command(node, hf.Name(), "app.js").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "SORT HELPERS OK") {
		t.Fatalf("account sort helpers: %v\n%s", err, out)
	}
}
