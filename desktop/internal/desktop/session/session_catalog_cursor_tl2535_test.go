package session

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/sessioncatalog"
)

func TestTL2535CatalogCursorRetry(t *testing.T) {
	for _, changes := range []int{1, 2} {
		t.Run(fmt.Sprintf("stale%d", changes), func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			target := sessioncatalog.DirectoryTarget{Path: dir, Scope: "global"}
			var catalog *sessioncatalog.Catalog
			var last sessioncatalog.SessionRecord
			var writeErr error
			armed, writes := false, 0
			// ListSessions captures Revision before Now and rejects stale cursors
			// before Now. Move the last row to the front on each first page so
			// page two sees a stale cursor. UpsertSession itself also reads Now.
			now := func() time.Time {
				if armed && writes < changes {
					armed = false
					writes++
					last.LastActivityAt = int64(sessioncatalog.MaxLimit + 1 + writes)
					writeErr = catalog.UpsertSession(ctx, last)
					armed = writeErr == nil
				}
				return time.Now()
			}
			catalog, err := sessioncatalog.Open(ctx, sessioncatalog.Options{
				InMemory: true, DisableRepair: true, Now: now,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = catalog.Close(ctx) })
			for i := 0; i <= sessioncatalog.MaxLimit; i++ {
				last = sessioncatalog.SessionRecord{
					Path: filepath.Join(dir, fmt.Sprintf("session-%03d.jsonl", i)), Directory: dir,
					Scope: "global", LastActivityAt: int64(sessioncatalog.MaxLimit + 1 - i),
					TurnsState: sessioncatalog.TurnsValid, Health: sessioncatalog.HealthOK,
				}
				if err := catalog.UpsertSession(ctx, last); err != nil {
					t.Fatal(err)
				}
			}
			armed = true
			rows, err := ListCatalogSessionsForDirectory(ctx, catalog, target, dir)
			if writeErr != nil || writes != changes {
				t.Fatalf("revision changes=%d, want %d; write error=%v", writes, changes, writeErr)
			}
			if changes == 2 {
				if err == nil || len(rows) != 0 {
					t.Fatalf("two stale cursors: rows=%d err=%v, want an error without partial rows", len(rows), err)
				}
				return
			}
			if err != nil || len(rows) != sessioncatalog.MaxLimit+1 || rows[0].Path != last.Path {
				t.Fatalf("one stale cursor: rows=%d err=%v, want a complete restart with %q first", len(rows), err, last.Path)
			}
			for i, row := range rows {
				if row.LastActivityAt != int64(sessioncatalog.MaxLimit+2-i) {
					t.Fatalf("row %d has activity %d, want the updated order without gaps or duplicates", i, row.LastActivityAt)
				}
			}
		})
	}
}
