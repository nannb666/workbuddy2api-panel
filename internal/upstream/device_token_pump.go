// device_token_pump.go 在临时目录按需编译极小的 N-API 消息泵。
// 官方 Turing SDK 的异步完成回调挂在宿主消息循环上：macOS 是 CFRunLoop，
// Windows 是线程消息队列。普通 Node 进程的 libuv 不会推动它们，时间一长
// fetchDeviceToken 就会超时，因此辅助脚本定时调用泵来推动消息队列。
package upstream

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

const deviceTokenCFPumpSource = `#include <CoreFoundation/CoreFoundation.h>
#include <stddef.h>
#include <stdint.h>

typedef struct napi_env__* napi_env;
typedef struct napi_value__* napi_value;
typedef struct napi_callback_info__* napi_callback_info;
typedef napi_value (*napi_callback)(napi_env, napi_callback_info);

extern int napi_create_function(napi_env env, const char* utf8name, size_t length, napi_callback cb, void* data, napi_value* result);
extern int napi_set_named_property(napi_env env, napi_value object, const char* utf8name, napi_value value);
extern int napi_get_undefined(napi_env env, napi_value* result);

static napi_value Pump(napi_env env, napi_callback_info info) {
    (void)info;
    CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.02, false);
    napi_value undef = NULL;
    napi_get_undefined(env, &undef);
    return undef;
}

__attribute__((visibility("default")))
napi_value napi_register_module_v1(napi_env env, napi_value exports) {
    napi_value fn = NULL;
    napi_create_function(env, "pump", 4, Pump, NULL, &fn);
    napi_set_named_property(env, exports, "pump", fn);
    return exports;
}`

const deviceTokenWinPumpSource = `#include <windows.h>
#include <stddef.h>
#include <stdint.h>

typedef struct napi_env__* napi_env;
typedef struct napi_value__* napi_value;
typedef struct napi_callback_info__* napi_callback_info;
typedef napi_value (*napi_callback)(napi_env, napi_callback_info);

typedef int (*napi_create_function_fn)(napi_env, const char*, size_t, napi_callback, void*, napi_value*);
typedef int (*napi_set_named_property_fn)(napi_env, napi_value, const char*, napi_value);
typedef int (*napi_get_undefined_fn)(napi_env, napi_value*);

static napi_create_function_fn p_create_function = NULL;
static napi_set_named_property_fn p_set_named_property = NULL;
static napi_get_undefined_fn p_get_undefined = NULL;

static void resolve_napi_from(HMODULE mod) {
    if (!mod) return;
    if (!p_create_function) {
        p_create_function = (napi_create_function_fn)(void*)GetProcAddress(mod, "napi_create_function");
    }
    if (!p_set_named_property) {
        p_set_named_property = (napi_set_named_property_fn)(void*)GetProcAddress(mod, "napi_set_named_property");
    }
    if (!p_get_undefined) {
        p_get_undefined = (napi_get_undefined_fn)(void*)GetProcAddress(mod, "napi_get_undefined");
    }
}

static void resolve_napi(void) {
    // Windows 下 node.exe 导出 napi_*，部分宿主放在 node.dll。
    resolve_napi_from(GetModuleHandleW(NULL));
    if (!p_create_function) resolve_napi_from(GetModuleHandleW(L"node.dll"));
}

static napi_value Pump(napi_env env, napi_callback_info info) {
    MSG msg;
    int pumped = 0;
    (void)info;
    while (pumped < 256 && PeekMessageW(&msg, NULL, 0, 0, PM_REMOVE)) {
        TranslateMessage(&msg);
        DispatchMessageW(&msg);
        pumped++;
    }
    napi_value undef = NULL;
    if (p_get_undefined) p_get_undefined(env, &undef);
    return undef;
}

__declspec(dllexport)
napi_value napi_register_module_v1(napi_env env, napi_value exports) {
    napi_value fn = NULL;
    resolve_napi();
    if (p_create_function) p_create_function(env, "pump", 4, Pump, NULL, &fn);
    if (p_set_named_property && fn) p_set_named_property(env, exports, "pump", fn);
    return exports;
}`

// deviceTokenGuestPath 在 Wine 下把宿主路径转成 Z:\ 形式；原生运行原样返回。
func deviceTokenGuestPath(p string, underWine bool) string {
	if !underWine {
		return p
	}
	return winePathOf(p)
}

// deviceTokenMinimalWindowsEnv 只把子进程必需的系统变量交给官方 SDK，
// 不把面板宿主进程的环境变量（含凭据或 NODE_OPTIONS 等）透传过去。
func deviceTokenMinimalWindowsEnv() []string {
	keys := []string{
		"SystemRoot", "WINDIR", "SystemDrive", "TEMP", "TMP",
		"USERPROFILE", "LOCALAPPDATA", "APPDATA", "ProgramData",
		"ComSpec", "PATH", "PATHEXT",
	}
	var env []string
	for _, k := range keys {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// compileDeviceTokenPump 在临时目录生成 pump.node；没有可用编译器时返回空串，
// 辅助脚本会退化为直接调用 SDK。
func compileDeviceTokenPump(tmpDir string, isWinBinary bool) string {
	srcName := "cfpump.c"
	src := deviceTokenCFPumpSource
	if isWinBinary {
		srcName = "winpump.c"
		src = deviceTokenWinPumpSource
	}
	srcPath := filepath.Join(tmpDir, srcName)
	outPath := filepath.Join(tmpDir, "pump.node")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		return ""
	}
	type attempt struct {
		bin  string
		args []string
	}
	var attempts []attempt
	switch {
	case runtime.GOOS == "darwin" && !isWinBinary:
		arch := runtime.GOARCH
		if arch == "arm64" || arch == "amd64" {
			attempts = append(attempts, attempt{"clang", []string{
				"-arch", arch, "-bundle", "-undefined", "dynamic_lookup", "-O2",
				"-framework", "CoreFoundation", "-o", outPath, srcPath,
			}})
		}
	case runtime.GOOS == "windows" && isWinBinary:
		attempts = append(attempts,
			attempt{"cl", []string{"/nologo", "/O2", "/LD", "/DUNICODE", "/D_UNICODE", "/Fe:" + outPath, srcPath, "user32.lib"}},
			attempt{"clang-cl", []string{"/nologo", "/O2", "/LD", "/DUNICODE", "/D_UNICODE", "/Fe:" + outPath, srcPath, "user32.lib"}},
		)
	case runtime.GOOS != "windows" && isWinBinary:
		attempts = append(attempts, attempt{"x86_64-w64-mingw32-gcc", []string{"-shared", "-O2", "-o", outPath, srcPath}})
	}
	for _, a := range attempts {
		cmd := exec.Command(a.bin, a.args...)
		cmd.SysProcAttr = deviceTokenSysProcAttr()
		if err := cmd.Run(); err == nil {
			if info, err := os.Stat(outPath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return outPath
			}
		}
	}
	return ""
}
