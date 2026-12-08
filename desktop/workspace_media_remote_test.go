package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMediaTokenStore_MemoryLRU32MiBBudget(t *testing.T) {
	store := newMediaTokenStore()
	chunk := make([]byte, 10*1024*1024) // 10 MiB each

	t1 := store.createMemory(chunk, "a.png", "image/png", "image", time.Now())
	t2 := store.createMemory(chunk, "b.png", "image/png", "image", time.Now())
	t3 := store.createMemory(chunk, "c.png", "image/png", "image", time.Now())
	if store.memUsed != 30*1024*1024 {
		t.Fatalf("expected memUsed=30MiB, got %d", store.memUsed)
	}

	// Touch t1 so t2 becomes LRU.
	if store.get(t1) == nil {
		t.Fatalf("expected t1 to be present")
	}

	// Adding a 4th 10 MiB item exceeds 32 MiB budget and must evict LRU (t2).
	t4 := store.createMemory(chunk, "d.png", "image/png", "image", time.Now())
	if store.memUsed > remoteMediaPoolMaxBytes {
		t.Fatalf("memUsed %d exceeds 32 MiB budget %d", store.memUsed, remoteMediaPoolMaxBytes)
	}
	if store.get(t2) != nil {
		t.Fatalf("expected LRU token t2 to be evicted")
	}
	if store.get(t1) == nil || store.get(t3) == nil || store.get(t4) == nil {
		t.Fatalf("expected t1, t3, t4 to remain cached")
	}
}

func TestWorkspaceMediaMiddleware_RemoteMemoryHeadersAndRange(t *testing.T) {
	app := &App{}
	payload := []byte("%PDF-1.7 test payload bytes")
	tok := app.ensureMediaTokenStore().createMemory(payload, "报告.pdf", "application/pdf", "pdf", time.Unix(1700000000, 0))

	handler := app.workspaceMediaMiddleware()(http.NotFoundHandler())

	// 1. Inline PDF preview + Range request (http.ServeContent)
	req := httptest.NewRequest(http.MethodGet, "/__reasonix_workspace_media/"+tok+"/report.pdf", nil)
	req.Header.Set("Range", "bytes=0-7")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content for Range request, got %d", rec.Code)
	}
	if rec.Body.String() != "%PDF-1.7" {
		t.Fatalf("expected range body '%%PDF-1.7', got %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/pdf" {
		t.Fatalf("Content-Type = %q, want application/pdf", got)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "inline") || !strings.Contains(strings.ToLower(cd), "filename*=") {
		t.Fatalf("Content-Disposition = %q, want inline with RFC 6266 filename*", cd)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.HasPrefix(got, "private") {
		t.Fatalf("Cache-Control = %q, want private*", got)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 'none'") {
		t.Fatalf("CSP = %q, want script-src 'none'", got)
	}

	// 2. Attachment download branch (?download=1)
	req2 := httptest.NewRequest(http.MethodGet, "/__reasonix_workspace_media/"+tok+"/report.pdf?download=1", nil)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for attachment download, got %d", rec2.Code)
	}
	if got := rec2.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("attachment Content-Type = %q, want application/octet-stream", got)
	}
	cd2 := rec2.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd2, "attachment") || !strings.Contains(strings.ToLower(cd2), "filename*=") {
		t.Fatalf("attachment Content-Disposition = %q, want attachment with RFC 6266 filename*", cd2)
	}
}
