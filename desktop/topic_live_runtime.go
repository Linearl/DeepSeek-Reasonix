package main

import (

)

// preferLiveSessionPath chooses which session a topic row should open.
// A live runtime wins over ordinary catalog rows (RepresentativePath,
// canonical leaf, and the covering parent that continue would follow).
// An explicit non-ordinary path (History inspect) is left alone.
func preferLiveSessionPath(requested, live string, ordinary ...string) string {
	liveKey := sessionRuntimeKey(live)
	if liveKey == "" {
		return requested
	}
	reqKey := sessionRuntimeKey(requested)
	if reqKey == "" || reqKey == liveKey {
		if reqKey == "" {
			return live
		}
		return requested
	}
	if len(ordinary) == 0 {
		return live
	}
	for _, path := range ordinary {
		if sessionRuntimeKey(path) == reqKey {
			return live
		}
	}
	return requested
}


















