package main

import (


)







// replacePathInList rewrites one root inside a path list, preserving order and every
// entry that does not match. It reports whether anything changed.
func replacePathInList(list []string, from, to string) ([]string, bool) {
	out := make([]string, len(list))
	copy(out, list)
	changed := false
	for i, entry := range list {
		if sameProjectRoot(entry, from) {
			out[i] = to
			changed = true
		}
	}
	return out, changed
}
