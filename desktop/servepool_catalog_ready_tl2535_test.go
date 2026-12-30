package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/servepool"
	"reasonix/internal/sessioncatalog"
)

const tl2535UnavailableMessage = "session directory unavailable, retry later"

func tl2535TempProject(t *testing.T) (*App, string, string) {
	t.Helper()
	state, root := t.TempDir(), t.TempDir()
	isolateDesktopUserDirs(t)
	t.Setenv("REASONIX_STATE_HOME", state)
	app := NewApp()
	if err := addProject(root, "TL2535"); err != nil {
		t.Fatal(err)
	}
	dir := desktopSessionDir(root)
	if rel, err := filepath.Rel(state, dir); err != nil || !filepath.IsLocal(rel) || rel == "." || filepath.Base(dir) != "sessions" {
		t.Fatalf("session directory outside temporary state: %q", dir)
	}
	return app, root, dir
}

func TestTL2535ServePoolCatalogReopenedEmptyProjection(t *testing.T) {
	app, root, dir := tl2535TempProject(t)
	t.Setenv("REASONIX_SESSION_CATALOG_MEMORY", "0")
	ctx := context.Background()
	db := filepath.Join(t.TempDir(), "catalog.db")
	open := func() *sessioncatalog.Catalog {
		t.Helper()
		c, err := sessioncatalog.Open(ctx, sessioncatalog.Options{Path: db, DisableRepair: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := c.Close(ctx); err != nil {
				t.Error(err)
			}
		})
		if c.Status().Mode != sessioncatalog.ModeDisk {
			t.Fatal("expected a disk catalog")
		}
		app.sessionCatalog.Store(c)
		return c
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	first := open()
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("initial scan: rows=%#v err=%v, want an empty list", rows, err)
	}
	app.sessionCatalog.Store(nil)
	if err := first.Close(ctx); err != nil {
		t.Fatal(err)
	}
	// A persisted, unchanged empty projection must become readable after
	// integrity validation even when no new revision is published.
	unchanged := open()
	before := unchanged.Status().Revision
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || rows == nil || len(rows) != 0 || unchanged.Status().Revision != before {
		t.Fatalf("unchanged rescan: rows=%#v err=%v revision=%d, want [] at revision %d", rows, err, unchanged.Status().Revision, before)
	}
	app.sessionCatalog.Store(nil)
	if err := unchanged.Close(ctx); err != nil {
		t.Fatal(err)
	}
	want := writeTopicSessionWithPrompt(t, dir, "tl2535-offline.jsonl", "", "", root, "created offline", time.Now())
	reopened := open()
	t.Logf("before first scan after reopen: %+v", reopened.DirectoryStatus(ctx, dir))
	if rows, err := app.servePoolSessionsForRoot(root); err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
		t.Errorf("before rescan: rows=%#v err=%v, want a retryable error", rows, err)
	}
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || len(rows) != 1 || rows[0].Path != want {
		t.Fatalf("after rescan: rows=%+v err=%v, want %q", rows, err, want)
	}
}

func TestTL2535ServePoolCatalogMissingGrace(t *testing.T) {
	app, root, dir := tl2535TempProject(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	kept := writeTopicSessionWithPrompt(t, dir, "tl2535-kept.jsonl", "", "", root, "still here", now)
	gone := writeTopicSessionWithPrompt(t, dir, "tl2535-gone.jsonl", "", "", root, "missing", now)
	ctx := context.Background()
	c, err := sessioncatalog.Open(ctx, sessioncatalog.Options{
		InMemory: true, DisableRepair: true, MissingGrace: time.Minute,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	app.sessionCatalog.Store(c)
	t.Cleanup(func() { app.stopSessionCatalog(time.Second) })
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if err := os.Rename(gone, gone+".away"); err != nil {
		t.Fatal(err)
	}
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if row, ok, err := c.GetSession(ctx, gone); err != nil || !ok || row.MissingSince == 0 {
		t.Fatalf("missing row not retained during grace: ok=%v missing=%d err=%v", ok, row.MissingSince, err)
	}
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || len(rows) != 1 || rows[0].Path != kept {
		t.Fatalf("during grace: rows=%+v err=%v, want only %q", rows, err, kept)
	}
	now = now.Add(2 * time.Minute)
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if _, ok, err := c.GetSession(ctx, gone); err != nil || ok {
		t.Fatalf("unchanged directory skipped grace cleanup: ok=%v err=%v", ok, err)
	}
}

func TestTL2535ServePoolCatalogSameSignatureRecovery(t *testing.T) {
	app, root, dir := tl2535TempProject(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	want := writeTopicSessionWithPrompt(t, dir, "tl2535-restored.jsonl", "", "", root, "restored", time.Now())
	installSessionCatalogForTest(t, app, dir, "project", root)
	ctx := context.Background()
	c := app.sessionCatalog.Load()
	if !c.DirectoryScanReady(ctx, dir) {
		t.Fatal("initial scan did not reach ready")
	}
	// A file at the directory path fails os.Stat's IsDir check on both
	// Windows and POSIX. Restore the original files with unchanged mtimes.
	if err := os.Rename(dir, dir+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("temporary obstruction"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "project", WorkspaceRoot: root}
	if err := c.ReconcileDirectory(ctx, target); err == nil || c.DirectoryStatus(ctx, dir).State != "degraded" {
		t.Fatalf("obstructed path: status=%+v err=%v, want degraded", c.DirectoryStatus(ctx, dir), err)
	}
	if rows, err := app.servePoolSessionsForRoot(root); err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
		t.Errorf("degraded: rows=%+v err=%v, want a retryable error", rows, err)
	}
	if err := os.Rename(dir, dir+".obstruction"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir+".saved", dir); err != nil {
		t.Fatal(err)
	}
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if status := c.DirectoryStatus(ctx, dir); status.State != "ready" || status.Error != "" {
		t.Errorf("restored directory: status=%+v, want ready without an error", status)
	}
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || len(rows) != 1 || rows[0].Path != want {
		t.Fatalf("restored directory: rows=%+v err=%v, want %q", rows, err, want)
	}
}

func TestTL2535ServePoolCatalogNeverCreatedDirectory(t *testing.T) {
	app, root, dir := tl2535TempProject(t)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected no session directory before first scan, stat error=%v", err)
	}
	installSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("scanned absent directory: rows=%#v err=%v, want an empty list", rows, err)
	}
}

func TestTL2535ServePoolCatalogScopeChange(t *testing.T) {
	app, root, dir := tl2535TempProject(t)
	installSessionCatalogForTest(t, app, dir, "project", root)
	// Same path and signature, but a different scope now owns the projection.
	reconcileSessionCatalogForTest(t, app, dir, "global", "")
	if rows, err := app.servePoolSessionsForRoot(root); err == nil || len(rows) != 0 {
		t.Fatalf("stale project verification: rows=%#v err=%v", rows, err)
	}
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("restored project projection: rows=%#v err=%v, want an empty list", rows, err)
	}
}

func TestTL2535ServePoolCatalogScopeChangeDuringRead(t *testing.T) {
	t.Run("empty after move", func(t *testing.T) { checkScopeChangeDuringRead171(t, "", "global") })
	t.Run("project topic stays visible", func(t *testing.T) { checkScopeChangeDuringRead171(t, "kept", "project") })
}

func checkScopeChangeDuringRead171(t *testing.T, topic, wantScope string) {
	t.Helper()
	app, root, dir := tl2535TempProject(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Only a session without a topic follows the scope of the directory scan.
	path := writeTopicSessionWithPrompt(t, dir, "tl2535-scope.jsonl", topic, "", root, "before switch", time.Now())
	ctx := context.Background()
	var onRead func()
	c, err := sessioncatalog.Open(ctx, sessioncatalog.Options{
		InMemory: true, DisableRepair: true,
		Now: func() time.Time {
			// ListSessions has selected its scope but has not sent the SQL yet.
			if f := onRead; f != nil {
				onRead = nil // ReconcileDirectory also calls Now.
				f()
			}
			return time.Now()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	app.sessionCatalog.Store(c)
	t.Cleanup(func() { app.stopSessionCatalog(time.Second) })
	reconcileSessionCatalogForTest(t, app, dir, "project", root)
	if rows, err := app.servePoolSessionsForRoot(root); err != nil || len(rows) != 1 || rows[0].Path != path {
		t.Fatalf("before switch: rows=%+v err=%v, want %q", rows, err, path)
	}
	onRead = func() { reconcileSessionCatalogForTest(t, app, dir, "global", "") }
	rows, err := app.servePoolSessionsForRoot(root)
	record, ok, readErr := c.GetSession(ctx, path)
	next := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global"}
	if onRead != nil || app.sessionCatalog.Load() != c || readErr != nil || !ok || record.Scope != wantScope || !c.CurrentDirectoryScanReady(ctx, next) {
		t.Fatalf("expected the same catalog to be ready under global scope: scope=%q ok=%v err=%v", record.Scope, ok, readErr)
	}
	if err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
		t.Fatalf("scope changed during query: rows=%#v err=%v, want a retryable error", rows, err)
	}
}

func TestTL2535ServePoolCatalogReadiness(t *testing.T) {
	for _, scope := range []string{"project", "global"} {
		t.Run(scope, func(t *testing.T) {
			isolateDesktopUserDirs(t)
			app := NewApp()
			project := t.TempDir()
			if err := addProject(project, "TL2535"); err != nil {
				t.Fatal(err)
			}
			root, otherRoot, otherScope := project, "", "global"
			list := func() ([]servepool.SessionEntry, error) { return app.servePoolSessionsForRoot(project) }
			other := app.globalServePoolSessions
			if scope == "global" {
				root, otherRoot, otherScope = "", project, "project"
				list, other = other, list
			}
			dir, empty := desktopSessionDir(root), desktopSessionDir(otherRoot)
			for _, path := range []string{dir, empty} {
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			want := writeTopicSessionWithPrompt(t, dir, "tl2535-ready.jsonl", "", "", root, "first question", time.Now())
			checkUnavailable := func(t *testing.T) {
				if rows, err := list(); err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
					t.Fatalf("got rows=%+v err=%v, want a retryable error without rows", rows, err)
				}
				if rows := app.listSessionsFromDir(dir, ""); rows == nil || len(rows) != 0 {
					t.Fatalf("desktop fallback: got %#v, want a non-nil empty list", rows)
				}
			}
			t.Run("unpublished", checkUnavailable)
			installSessionCatalogForTest(t, app, empty, otherScope, otherRoot)
			t.Run("unscanned", checkUnavailable)
			t.Run("readyEmpty", func(t *testing.T) {
				if rows, err := other(); err != nil || rows == nil || len(rows) != 0 {
					t.Fatalf("got rows=%#v err=%v, want a non-nil empty list", rows, err)
				}
			})
			reconcileSessionCatalogForTest(t, app, dir, scope, root)
			t.Run("sameRequestAfterScan", func(t *testing.T) {
				if rows, err := list(); err != nil || len(rows) != 1 || rows[0].Path != want || rows[0].Running {
					t.Fatalf("got rows=%+v err=%v, want only %q with no running tab", rows, err, want)
				}
			})
		})
	}
}

func TestTL2535ServePoolCatalogQueryFailure(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	dir := desktopSessionDir("")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTopicSessionWithPrompt(t, dir, "tl2535-query.jsonl", "", "", "", "query failure", time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.ctx = ctx
	var onRead func()
	catalog, err := sessioncatalog.Open(ctx, sessioncatalog.Options{
		InMemory: true, DisableRepair: true,
		Now: func() time.Time {
			// ListSessions calls Now after the readiness check, before QueryContext.
			if onRead != nil {
				onRead()
			}
			return time.Now()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	app.sessionCatalog.Store(catalog)
	t.Cleanup(func() { app.stopSessionCatalog(time.Second) })
	reconcileSessionCatalogForTest(t, app, dir, "global", "")
	if rows, err := app.globalServePoolSessions(); err != nil || len(rows) != 1 {
		t.Fatalf("setup: rows=%+v err=%v, want one readable session", rows, err)
	}
	// A rebuild can unpublish the catalog while its database is still readable.
	onRead = func() { app.sessionCatalog.Store(nil) }
	rows, err := app.globalServePoolSessions()
	wasRemoved := app.sessionCatalog.Swap(catalog) == nil
	if !wasRemoved || err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
		t.Errorf("removed=%v rows=%+v err=%v, want no rows from a retired catalog", wasRemoved, rows, err)
	}
	onRead = cancel
	rows, err = app.globalServePoolSessions()
	if ctx.Err() == nil || err == nil || err.Error() != tl2535UnavailableMessage || len(rows) != 0 {
		t.Fatalf("context=%v rows=%+v err=%v, want cancellation and a listing error without rows", ctx.Err(), rows, err)
	}
	if rows := app.listSessionsFromDir(dir, ""); rows == nil || len(rows) != 0 {
		t.Fatalf("desktop query failure: got %#v, want a non-nil empty list", rows)
	}
}
