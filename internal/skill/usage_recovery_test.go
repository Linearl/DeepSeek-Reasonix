package skill

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func usageCovered(t *testing.T) (*Store, *usageJournal, time.Time) {
	t.Helper()
	s, j, now := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/quiet.md", "---\ndescription: test\n---\nbody")
	sks := s.List()
	for day := -119; day <= 0; day++ {
		j.now = func() time.Time { return now.AddDate(0, 0, day) }
		j.observe(sks)
	}
	j.now = func() time.Time { return now }
	if row := usageRows(t, s)["quiet"]; row.Since != now.AddDate(0, 0, -120).UnixMilli() {
		t.Fatal("missing baseline")
	}
	return s, j, now
}

func usageWriterFixture(t *testing.T, j *usageJournal) *sql.DB {
	t.Helper()
	db, err := j.open(false, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestSkillUsageWriteLock(t *testing.T) {
	s, j, _ := usageCovered(t)
	db := usageWriterFixture(t, j)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE meta SET started=started"); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, s.projectRoot, ".reasonix/skills/new.md", "---\ndescription: test\n---\nnew")
	done := make(chan string, 3)
	start := time.Now()
	go func() { s.List(); done <- "list" }()
	go func() { s.List(); done <- "list" }()
	go func() {
		if _, err := NewReadSkillTool(s).Execute(context.Background(), []byte(`{"name":"quiet"}`)); err != nil {
			t.Errorf("tool: %v", err)
		}
		done <- "read_skill"
	}()
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	var completed []string
	for len(completed) < 3 {
		select {
		case name := <-done:
			completed = append(completed, name)
		case <-timer.C:
			t.Errorf("SQLite lock still blocking business at 300ms, completed %v", completed)
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("business latency %v", time.Since(start))
	_ = tx.Rollback()
	r, err := j.report(s.discoveredSkills(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range r.Items {
		if row.Name != "quiet" {
			continue
		}
		if len(row.Calls) == 1 && row.Calls[0].Result == "loaded" {
			return
		}
		if r.Gap == 0 || row.Since > 0 && r.Now-row.Since >= 90*coverageInterval.Milliseconds() {
			t.Fatalf("silent loss: %+v", r)
		}
	}
}

func TestSkillUsageFaultRecovery(t *testing.T) {
	for _, fault := range []string{"read-only", "begin", "finish"} {
		t.Run(fault, func(t *testing.T) {
			s, j, now := usageCovered(t)
			dir := filepath.Dir(j.dir)
			dbfile := filepath.Join(j.dir, "history.db")
			marker := filepath.Join(j.dir, "gap")
			fallback := filepath.Join(dir, "skill-usage.gap")
			old := now.AddDate(0, 0, -150)
			// Make the normal gap marker unwritable, also testing loss of the fallback.
			for _, p := range []string{marker, fallback} {
				if p == fallback && fault != "finish" {
					continue
				}
				if err := os.WriteFile(p, []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, old, old); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, 0400); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(p, 0600) })
			}
			if fault == "read-only" {
				for _, p := range []string{dbfile, j.dir} {
					if err := os.Chmod(p, 0500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { os.Chmod(p, 0700) })
				}
			} else {
				op := "INSERT"
				if fault == "finish" {
					op = "UPDATE"
				}
				db := usageWriterFixture(t, j)
				if _, err := db.Exec("CREATE TRIGGER deny BEFORE " + op + " ON calls BEGIN SELECT RAISE(ABORT,'blocked'); END"); err != nil {
					t.Fatal(err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := NewReadSkillTool(s).Execute(context.Background(), []byte(`{"name":"quiet"}`)); err != nil {
				t.Fatalf("business failed: %v", err)
			}
			check := func(phase string, reader *usageJournal) {
				t.Helper()
				r, err := reader.report(s.discoveredSkills(), nil)
				if err != nil || len(r.Items) != 1 {
					t.Fatalf("%s unable to read fixture: %v", phase, err)
				}
				row := r.Items[0]
				if fault == "read-only" && len(row.Calls) == 1 {
					t.Skip("file permissions bypassed on this platform")
				}
				if fault == "finish" && (len(row.Calls) != 1 || row.Calls[0].Result != "unfinished") {
					t.Errorf("finish invented result %+v", row.Calls)
				}
				if fault != "finish" && len(row.Calls) != 0 {
					t.Errorf("unexpected write %+v", row.Calls)
				}
				if r.Gap < now.UnixMilli() || row.Since > 0 && r.Now-row.Since >= 90*coverageInterval.Milliseconds() {
					t.Errorf("%s false sufficient coverage since=%d gap=%d", phase, row.Since, r.Gap)
				}
			}
			check("fault", j)
			if err := os.Chmod(j.dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dbfile, 0600); err != nil {
				t.Fatal(err)
			}
			if fault != "read-only" {
				db := usageWriterFixture(t, j)
				if _, err := db.Exec("DROP TRIGGER deny"); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			// Reopening for writes must persist the interruption even if no marker could be written.
			s.ConfigureUsage(dir, "desktop")
			s.usage.now = func() time.Time { return now.Add(time.Hour) }
			s.List()
			check("reopened", s.usage)
			db := usageWriterFixture(t, s.usage)
			var gap int64
			if err := db.QueryRow("SELECT gap FROM meta").Scan(&gap); err != nil || gap < now.UnixMilli() {
				t.Errorf("gap not durable after recovery: %d %v", gap, err)
			}
		})
	}
}

func TestSkillUsagePersistentLock(t *testing.T) {
	s, j, now := usageCovered(t)
	db := usageWriterFixture(t, j)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE meta SET started=started"); err != nil {
		t.Fatal(err)
	}
	tool := NewReadSkillTool(s)
	load := func() {
		t.Helper()
		if _, err := tool.Execute(context.Background(), []byte(`{"name":"quiet"}`)); err != nil {
			t.Fatal(err)
		}
	}
	load()
	// Hold the external lock through the writer's timeout and read barrier.
	r, err := j.report(s.discoveredSkills(), nil)
	if err != nil || len(r.Items) != 1 || r.Gap < now.UnixMilli() || len(r.Items[0].Calls) != 0 || r.Items[0].Since > 0 && r.Items[0].Since < now.UnixMilli() {
		t.Fatalf("locked writer concealed lost invocation: %+v %v", r, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	load()
	r, err = j.report(s.discoveredSkills(), nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 1 || r.Items[0].Calls[0].Result != "loaded" || r.Gap < now.UnixMilli() {
		t.Fatalf("writer did not recover: %+v %v", r, err)
	}
}

func TestSkillUsageQueuePressure(t *testing.T) {
	s, j, now := usageCovered(t)
	started, release := make(chan struct{}), make(chan struct{})
	j.write("hold", func(*sql.DB) error { close(started); <-release; return nil })
	<-started
	for range maxUsageBacklog {
		if !j.write("fixture", func(*sql.DB) error { return nil }) {
			close(release)
			t.Fatal("early drop")
		}
	}
	if _, err := NewReadSkillTool(s).Execute(context.Background(), []byte(`{"name":"quiet"}`)); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := FlushUsage(ctx, filepath.Dir(j.dir)); err != nil {
		t.Fatal(err)
	}
	r, err := j.report(s.discoveredSkills(), nil)
	if err != nil || r.Gap < now.UnixMilli() || len(r.Items) != 1 || len(r.Items[0].Calls) != 0 || r.Items[0].Since > 0 && r.Items[0].Since < now.UnixMilli() {
		t.Fatalf("drop concealed: %+v %v", r, err)
	}
}

func TestSkillUsageWriterLifetime(t *testing.T) {
	s, j, _ := usageFixture(t)
	writeSkill(t, s.projectRoot, ".reasonix/skills/guide.md", "---\ndescription: fixture\n---\nbody")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for n := 1; n <= 3; n++ {
		if _, err := NewReadSkillTool(s).Execute(ctx, []byte(`{"name":"guide"}`)); err != nil {
			t.Fatal(err)
		}
		if err := FlushUsage(ctx, filepath.Dir(j.dir)); err != nil {
			t.Fatal(err)
		}
		usageWriters.Lock()
		active := usageWriters.active[j.dir] != nil
		usageWriters.Unlock()
		if active {
			t.Fatal("flush left an idle writer registered")
		}
		if got := len(usageRows(t, s)["guide"].Calls); got != n {
			t.Fatalf("calls after reopening writer: %d, want %d", got, n)
		}
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := NewReadSkillTool(s).Execute(ctx, []byte(`{"name":"guide"}`)); err != nil {
				t.Error(err)
				return
			}
			if err := FlushUsage(ctx, filepath.Dir(j.dir)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	rows := usageRows(t, s)["guide"].Calls
	if len(rows) != 11 {
		t.Fatalf("lost calls during concurrent flush: %d", len(rows))
	}
	for _, row := range rows {
		if row.Result != "loaded" {
			t.Errorf("partial call after flush: %+v", row)
		}
	}
}

func TestSkillUsageShutdownGap(t *testing.T) {
	s, j, now := usageCovered(t)
	dir := filepath.Dir(j.dir)
	started, release := make(chan struct{}), make(chan struct{})
	if !j.write("hold", func(*sql.DB) error { close(started); <-release; return nil }) {
		t.Fatal("writer unavailable")
	}
	<-started
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := flushUsage(ctx, j.dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("read barrier: %v", err)
	}
	if gap, err := usageGap(j.dir); err != nil || gap != 0 {
		t.Fatalf("cancelled report broke coverage: %d %v", gap, err)
	}
	if err := FlushUsage(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown barrier: %v", err)
	}
	// Inspect disk while the worker is still stalled, then simulate losing
	// every in-memory hint on process exit.
	marker := filepath.Join(j.dir, "gap")
	if info, err := os.Stat(marker); err != nil || info.Size() == 0 {
		t.Fatalf("no durable shutdown gap: %v", err)
	}
	if err := os.Chtimes(marker, now, now); err != nil {
		t.Fatal(err)
	}
	usageWriters.Lock()
	delete(usageWriters.gaps, j.dir)
	usageWriters.Unlock()
	unblock()
	if err := FlushUsage(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	reopened := newUsageJournal(dir, s.projectRoot, "desktop")
	reopened.now = func() time.Time { return now }
	r, err := reopened.report(s.discoveredSkills(), nil)
	if err != nil || r.Gap != now.UnixMilli() || len(r.Items) != 1 || r.Items[0].Since > 0 && r.Items[0].Since < r.Gap {
		t.Fatalf("shutdown timeout concealed after restart: %+v %v", r, err)
	}
}

func TestSkillUsageInterruptedInitialization(t *testing.T) {
	for _, phase := range []string{"directory", "staging", "concurrent"} {
		t.Run(phase, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "统计 %SYN_DIR% #1")
			j := newUsageJournal(dir, t.TempDir(), "desktop")
			if err := os.MkdirAll(j.dir, 0700); err != nil {
				t.Fatal(err)
			}
			if phase == "staging" {
				if err := os.WriteFile(filepath.Join(j.dir, ".history-orphan.tmp"), []byte("incomplete"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(j.dir, "history.db")
			if db, err := j.open(false, true); err == nil {
				db.Close()
				t.Fatal("read created or exposed partial database")
			}
			workers := 1
			if phase == "concurrent" {
				workers = 6
			}
			var wg sync.WaitGroup
			start := make(chan struct{})
			for range workers {
				wg.Go(func() {
					<-start
					db, err := j.open(true, false)
					if err != nil {
						t.Errorf("first open: %v", err)
						return
					}
					if err := db.Close(); err != nil {
						t.Error(err)
					}
				})
			}
			close(start)
			wg.Wait()
			if _, err := os.Stat(j.dir + ".ready"); err != nil {
				t.Fatal(err)
			}
			wantFiles := 1
			if phase == "staging" {
				wantFiles++
			}
			if entries, err := os.ReadDir(j.dir); err != nil || len(entries) != wantFiles {
				t.Fatalf("unexpected files: %v %v", entries, err)
			}
			first, err := j.report(nil, nil)
			if err != nil || first.Started <= 0 {
				t.Fatalf("unusable database: %+v %v", first, err)
			}
			if err := os.Rename(j.dir, j.dir+"-moved"); err != nil {
				t.Fatal(err)
			}
			if db, err := j.open(true, false); err == nil {
				db.Close()
				t.Fatal("lost history silently recreated")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("missing history was replaced")
			}
			if err := os.Rename(j.dir+"-moved", j.dir); err != nil {
				t.Fatal(err)
			}
			if restored, err := j.report(nil, nil); err != nil || restored.Started != first.Started {
				t.Fatalf("failed to reopen original database: %+v %v", restored, err)
			}
		})
	}
}

func TestSkillUsageNoReplaceExistingDatabase(t *testing.T) {
	for _, data := range []string{"", "invalid"} {
		j := newUsageJournal(t.TempDir(), t.TempDir(), "desktop")
		if err := os.MkdirAll(j.dir, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(j.dir, "history.db")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if db, err := j.open(true, false); err == nil {
			db.Close()
			t.Fatal("damaged unmarked database silently replaced")
		}
		if raw, err := os.ReadFile(path); err != nil || string(raw) != data {
			t.Fatalf("existing bytes changed: %v", err)
		}
	}
}

func TestSkillUsagePublishedBeforeReady(t *testing.T) {
	s, j, _ := usageFixture(t)
	sk := Skill{Name: "guide", Scope: ScopeProject, Path: filepath.Join(s.projectRoot, "guide.md")}
	s.RecordLoad(context.Background(), sk, "slash", true)
	if err := FlushUsage(context.Background(), filepath.Dir(j.dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(j.dir + ".ready"); err != nil {
		t.Fatal(err)
	}
	before := usageRows(t, s)[sk.Name]
	if _, err := os.Stat(j.dir + ".ready"); !os.IsNotExist(err) {
		t.Fatal("report changed initialization state")
	}
	s.ConfigureUsage(filepath.Dir(j.dir), "desktop")
	after := usageRows(t, s)[sk.Name]
	if len(before.Calls) != 1 || len(after.Calls) != 1 || before.Calls[0] != after.Calls[0] {
		t.Fatal("published history changed while recovering readiness")
	}
	if _, err := os.Stat(j.dir + ".ready"); err != nil {
		t.Fatal(err)
	}
}
