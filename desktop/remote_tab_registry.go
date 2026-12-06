package main

import (
)



// reconcileTabStripOrder merges the preferred persisted order with every
// currently live local and remote tab id.
func reconcileTabStripOrder(preferred, localIDs, remoteIDs []string) []string {
	valid := make(map[string]bool, len(localIDs)+len(remoteIDs))
	for _, id := range localIDs {
		valid[id] = true
	}
	for _, id := range remoteIDs {
		valid[id] = true
	}
	seen := make(map[string]bool, len(valid))
	out := make([]string, 0, len(valid))
	appendID := func(id string) {
		if valid[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range preferred {
		appendID(id)
	}
	for _, id := range localIDs {
		appendID(id)
	}
	for _, id := range remoteIDs {
		appendID(id)
	}
	return out
}























const remoteTabReattachAttempts = 3




