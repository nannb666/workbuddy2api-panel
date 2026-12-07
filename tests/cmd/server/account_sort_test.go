package main

import "testing"

// 账号池排序配置 panel.account_sort：
//   - 缺字段 = 空键 = 后端默认顺序（老配置零回归）
//   - 键只认面板支持的 9 列，非法键（如旧版本残留的 group）一律回落默认
//   - 方向只认 -1/1，其余按降序（三态循环第一次点击的方向）
func TestAccountSortConfig(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantKey  string
		wantDir  int
	}{
		{"缺字段默认积分降序", `{}`, "credits", -1},
		{"显式空键回落积分降序", `{"panel":{"account_sort":{"key":"","dir":0}}}`, "credits", -1},
		{"空键方向也回落", `{"panel":{"account_sort":{"key":"","dir":1}}}`, "credits", -1},
		{"按积分降序", `{"panel":{"account_sort":{"key":"credits","dir":-1}}}`, "credits", -1},
		{"按请求次数升序", `{"panel":{"account_sort":{"key":"requests","dir":1}}}`, "requests", 1},
		{"按剩余比例降序", `{"panel":{"account_sort":{"key":"ratio","dir":-1}}}`, "ratio", -1},
		{"按当前并发降序", `{"panel":{"account_sort":{"key":"concurrency","dir":-1}}}`, "concurrency", -1},
		{"非法键回落", `{"panel":{"account_sort":{"key":"group","dir":-1}}}`, "credits", -1},
		{"非法方向按降序", `{"panel":{"account_sort":{"key":"tokens","dir":7}}}`, "tokens", -1},
		{"方向为零按降序", `{"panel":{"account_sort":{"key":"last_success","dir":0}}}`, "last_success", -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ParseConfig([]byte(tc.raw))
			if err != nil {
				t.Fatalf("ParseConfig: %v", err)
			}
			if c.Panel.AccountSort.Key != tc.wantKey || c.Panel.AccountSort.Dir != tc.wantDir {
				t.Fatalf("got {%q,%d} want {%q,%d}",
					c.Panel.AccountSort.Key, c.Panel.AccountSort.Dir, tc.wantKey, tc.wantDir)
			}
		})
	}
}
