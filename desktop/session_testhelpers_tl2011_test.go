package main

// session_testhelpers_tl2011.go — tl2011 S2 随件：writeSubagentArtifact 双份副本
// （包内版 internal/desktop/session/sessions_test.go 同款；测试 helper 双份同改义务，
// 登记 handoff 包141-交付-tl2011 §双份同改——先例 unixMilliOrZero tl2009）。
import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
)

func writeSubagentArtifact(t *testing.T, dir, ref, parentSession string) {
	t.Helper()
	subagentDir := filepath.Join(dir, "subagents")
	if err := os.MkdirAll(subagentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subagentDir, ref+".jsonl"), []byte(`{"role":"user","content":"sub"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := agent.SubagentMeta{
		Ref:           ref,
		Status:        agent.SubagentCompleted,
		Kind:          "task",
		Name:          "task",
		ParentSession: parentSession,
	}
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subagentDir, ref+".meta.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func occupyReadFileWithTimeoutSlots(t *testing.T) func() {
	t.Helper()
	filled := 0
	for filled < cap(readFileWithTimeoutSlots) {
		readFileWithTimeoutSlots <- struct{}{}
		filled++
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		for range filled {
			<-readFileWithTimeoutSlots
		}
	}
	t.Cleanup(release)
	return release
}
