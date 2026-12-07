package server

import (
	"testing"
	"time"

	"github.com/linguo2625469/workbuddy2api-panel/internal/upstream"
)

// 模型目录预校验：目录里的模型放行，不在目录里的直接判不存在；
// 目录为空（上游探测失败/负缓存中）时放行，避免误杀。
func TestModelKnownRejectsUnknownModel(t *testing.T) {
	oldDisabled := modelCatalogCheckDisabled
	modelCatalogCheckDisabled = false
	defer func() { modelCatalogCheckDisabled = oldDisabled }()

	dynamicModelsCache.Lock()
	oldIDs, oldFetched, oldFail := dynamicModelsCache.ids, dynamicModelsCache.fetched, dynamicModelsCache.lastFail
	dynamicModelsCache.ids = []upstream.ModelInfo{{ID: "deepseek-v4.1-flash"}}
	dynamicModelsCache.fetched = time.Now()
	dynamicModelsCache.lastFail = time.Time{}
	dynamicModelsCache.Unlock()
	defer func() {
		dynamicModelsCache.Lock()
		dynamicModelsCache.ids, dynamicModelsCache.fetched, dynamicModelsCache.lastFail = oldIDs, oldFetched, oldFail
		dynamicModelsCache.Unlock()
	}()

	h := &Handler{}
	if !h.modelKnown("cn", "deepseek-v4.1-flash", false) {
		t.Fatal("目录内模型应放行")
	}
	if h.modelKnown("cn", "DeepSeekv4.1Flask", false) {
		t.Fatal("目录外的拼写错误模型必须判不存在")
	}
	if !h.modelKnown("cn", "", false) {
		t.Fatal("空模型名不应在这里拒绝（交给上游报参数错）")
	}

	// 目录为空：无法判定 → 放行。
	dynamicModelsCache.Lock()
	dynamicModelsCache.ids = nil
	dynamicModelsCache.fetched = time.Time{}
	dynamicModelsCache.lastFail = time.Now() // 负缓存期内直接返回空
	dynamicModelsCache.Unlock()
	if !h.modelKnown("cn", "any-unknown-model", false) {
		t.Fatal("目录不可用时应放行")
	}
}
