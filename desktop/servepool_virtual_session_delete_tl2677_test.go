// tl2677 desktop-side tests for the virtual scope's delete op: the real
// desktop chain (App.deleteSession) must land GC's left-swipe delete in the
// SAME recycle semantics the desktop sidebar delete uses — the transcript
// moves into the session dir's .trash bucket with the trash-meta marker,
// byte-identical (禁硬删); project-scope targets are fenced; busy failures
// map to coded 409 with path-free copy (no [reasonix-holder …] block on the
// wire). Gateway-side set: gateway_virtual_delete_session_tl2677_test.go.
package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/servepool"
)

const tl2677DesktopSessionName = "tl2677-desktop-gone.jsonl"

var tl2677DesktopTranscriptBytes = []byte(`{"role":"user","content":"tl2677 desktop fixture"}` + "\n")

func gateDeleteCallTL2677(app *App, sessionPath string) (bool, int, string, []byte) {
	handled, status, contentType, payload, _ := app.servePoolVirtualSessionGate(servepool.VirtualSessionGateRequest{
		SessionPath: sessionPath,
		Op:          "delete-session",
	})
	return handled, status, contentType, payload
}

// 删除成功 = 桌面回收语义生效：204；原文 jsonl 离开会话目录；字节级原文与
// trash-meta 标记一起出现在 .trash 桶（App.deleteSession 链，禁硬删）。
func TestVirtualDeleteSessionTrashesGlobalSessionTL2677(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := desktopSessionDir("")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, tl2677DesktopSessionName)
	if err := os.WriteFile(path, tl2677DesktopTranscriptBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewApp()

	handled, status, contentType, payload := gateDeleteCallTL2677(app, path)
	if !handled || status != http.StatusNoContent || contentType != "" || len(payload) != 0 {
		t.Fatalf("delete = %v %d %q %q, want handled 204 empty (the serve delete-family success shape)", handled, status, contentType, payload)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("session file still in the session dir after delete: %v", err)
	}
	key := tl2677DesktopSessionName
	trashed := filepath.Join(dir, session.SessionTrashDir, key, key)
	got, err := os.ReadFile(trashed)
	if err != nil {
		t.Fatalf("trashed transcript missing at %s: %v", trashed, err)
	}
	if string(got) != string(tl2677DesktopTranscriptBytes) {
		t.Fatalf("trashed transcript bytes drifted: got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, session.SessionTrashDir, key, session.SessionTrashMetaFile)); err != nil {
		t.Fatalf("trash meta missing (the desktop trash chain must have performed the move): %v", err)
	}
}

// 项目域路径 = scope fence：coded 409 scope_mismatch，文件原样不动（普通项目
// 删除走既有 serve 链，行为不变）。
func TestVirtualDeleteSessionRefusesProjectScopeTL2677(t *testing.T) {
	isolateDesktopUserDirs(t)
	outside := filepath.Join(t.TempDir(), "proj-sessions", "tl2677-proj.jsonl")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, tl2677DesktopTranscriptBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewApp()

	handled, status, _, payload := gateDeleteCallTL2677(app, outside)
	if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "scope_mismatch") {
		t.Fatalf("project-scope delete = %v %d %q, want coded 409 scope_mismatch", handled, status, string(payload))
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("project-scope file disturbed through the virtual endpoint: %v", err)
	}
}

// 错误映射：busy 哨兵族与 lease 包装 → coded 409 session_busy，哨兵文案
// path-free（holder detail 块与本地路径不出网关）；不可归类错误 → coded 500
// delete_failed 通用文案，原文只进桌面日志。
func TestVirtualDeleteSessionErrorMappingTL2677(t *testing.T) {
	secret := filepath.Join("C:", "secret", "holder", "tl2677-busy.jsonl")

	handled, status, _, payload, _ := virtualSessionDeleteErrorResponse(secret, errSessionBusyElsewhere)
	if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "session_busy") {
		t.Fatalf("busy sentinel = %v %d %q, want coded 409 session_busy", handled, status, string(payload))
	}
	if strings.Contains(string(payload), "secret") {
		t.Fatalf("busy copy leaked the local path: %q", string(payload))
	}

	// The lease wrapper renders the FULL holder block as its Error() text
	// (usable holder identity required); the wire copy must be the
	// classified sentinel, never that block.
	wrapped := &session.SessionLeaseHeldBusyError{Cause: &agent.SessionLeaseError{
		Path: secret,
		Info: &agent.SessionLeaseInfo{SessionPath: secret, PID: os.Getpid(), Hostname: "tl2677-host", WriterID: "w-1"},
	}}
	if !strings.Contains(wrapped.Error(), "[reasonix-holder") {
		t.Fatalf("test precondition lost: SessionLeaseHeldBusyError no longer renders the holder block")
	}
	handled, status, _, payload, _ = virtualSessionDeleteErrorResponse(secret, wrapped)
	if !handled || status != http.StatusConflict || !strings.Contains(string(payload), "session_busy") {
		t.Fatalf("lease-wrapped busy = %v %d %q, want coded 409 session_busy", handled, status, string(payload))
	}
	if strings.Contains(string(payload), "reasonix-holder") || strings.Contains(string(payload), "secret") {
		t.Fatalf("holder detail block or local path crossed the wire: %q", string(payload))
	}

	handled, status, _, payload, _ = virtualSessionDeleteErrorResponse(secret, os.ErrNotExist)
	if !handled || status != http.StatusInternalServerError || !strings.Contains(string(payload), "delete_failed") {
		t.Fatalf("unclassified error = %v %d %q, want coded 500 delete_failed", handled, status, string(payload))
	}
	if strings.Contains(string(payload), "secret") || strings.Contains(string(payload), "file does not exist") {
		t.Fatalf("raw OS error text crossed the wire: %q", string(payload))
	}
}
