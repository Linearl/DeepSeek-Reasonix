package main

// history_warm_page_shims.go — tl2071 warm_page 迁 dhist 随件：类型绑定胶水面。
//
// HistorySliceRequest/HistorySlice 真源留根（history_slice.go，渲染管道手术件
// 本体），dhist 禁回指 main——形状判定（最新页 shape）与 Error/Stale 探测吃根
// 类型留此；LRU 存储 + stat 身份（size+mtimeNs）失效契约在 dhist 泛型缓存
// （WarmPageCache），键=归一化请求，与原 entry.req == normalizeHistorySliceRequest(req)
// 恒等。族外挂点 binds_history.go coldHistorySlice 两调用零改动。

import (
	dhist "reasonix/desktop/internal/desktop/history"
)

var historyWarmPageCache = dhist.NewWarmPageCache[HistorySliceRequest]()

// historyWarmPageMaxEntries 根别名（history_warm_page_test.go LRU 上界判据直指）。
const historyWarmPageMaxEntries = dhist.WarmPageMaxEntries

// historyWarmPageReqShape reports whether req is exactly the newest-page shape
// the switch flow issues (frontend HISTORY_PAGE_TURNS=60 plus backend
// defaults). Only that shape is cached or served: jump/manual requests keep
// their uncached semantics.
func historyWarmPageReqShape(req HistorySliceRequest) bool {
	n := normalizeHistorySliceRequest(req)
	return n.Cursor == "" && n.Turns == historyIdlePrefetchTurns &&
		n.Entries == defaultHistorySliceEntries && n.Bytes == defaultHistorySliceBytes
}

// lookupHistoryWarmPage returns the cached newest page when the session file's
// stat identity still matches the one the page was cut under.
func lookupHistoryWarmPage(sessionPath string, req HistorySliceRequest) (HistorySlice, bool) {
	if !historyWarmPageReqShape(req) {
		return HistorySlice{}, false
	}
	slice, ok := dhist.LookupWarmPage(historyWarmPageCache, sessionPath, normalizeHistorySliceRequest(req))
	if !ok {
		return HistorySlice{}, false
	}
	return slice.(HistorySlice), true
}

// storeHistoryWarmPage caches a freshly cut newest page. Best-effort: any
// non-cacheable shape/error just skips the cache.
func storeHistoryWarmPage(sessionPath string, req HistorySliceRequest, slice HistorySlice) {
	if !historyWarmPageReqShape(req) || slice.Error != "" || slice.Stale {
		return
	}
	dhist.StoreWarmPage(historyWarmPageCache, sessionPath, normalizeHistorySliceRequest(req), slice)
}

// resetHistoryWarmPageCache clears the cache; tests use it to observe cold
// reads and warm hits deterministically.
func resetHistoryWarmPageCache() {
	dhist.ResetWarmPageCache(historyWarmPageCache)
}
