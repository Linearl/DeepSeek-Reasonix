package boottrace

import (
	"time"

	"golang.org/x/sys/windows"
)

func processStart(entered time.Time, fallback, kind string) (time.Time, string) {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user) == nil {
		if t := time.Unix(0, created.Nanoseconds()); t.UnixMilli() > 0 && !t.After(entered) {
			return t, kind
		}
	}
	return entered, fallback
}
