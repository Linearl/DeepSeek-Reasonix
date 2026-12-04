package sysquit

import "sync/atomic"

var systemQuitRequested atomic.Bool

func MarkSystemQuitRequested() {
	systemQuitRequested.Store(true)
}

func ConsumeSystemQuitRequested() bool {
	return systemQuitRequested.Swap(false)
}
