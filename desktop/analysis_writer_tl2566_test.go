package main

import (
	"runtime"
	"testing"
	"time"
)

func TestAnalysisTarget2566QueuedWriter(t *testing.T) {
	a, tab, ctrl := analysisApp2566(t)
	a.mu.RLock()
	wrote := make(chan struct{})
	go func() {
		a.mu.Lock()
		a.mu.Unlock()
		close(wrote)
	}()

	// A failed TryRLock while our reader is still active proves the writer
	// has queued. A second RLock now cannot finish until the first one exits.
	deadline := time.Now().Add(5 * time.Second)
	for a.mu.TryRLock() {
		a.mu.RUnlock()
		if time.Now().After(deadline) {
			a.mu.RUnlock()
			t.Fatal("writer never queued")
		}
		runtime.Gosched()
	}
	result := make(chan analysisTarget, 1)
	go func() { result <- a.analysisTargetLocked("") }()
	select {
	case got := <-result:
		if got.tab != tab || got.ctrl != ctrl || got.generation != tab.SessionGeneration {
			t.Errorf("wrong active binding while writer queued")
		}
	case <-time.After(5 * time.Second):
		t.Error("diagnostic snapshot waited on a queued writer")
	}
	a.mu.RUnlock()
	select {
	case <-wrote:
	case <-time.After(5 * time.Second):
		t.Fatal("writer could not finish after snapshot")
	}
}
