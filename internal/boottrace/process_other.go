//go:build !windows

package boottrace

import "time"

func processStart(entered time.Time, fallback, _ string) (time.Time, string) {
	return entered, fallback
}
