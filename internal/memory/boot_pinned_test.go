package memory

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBootPinnedSnapshot2642(t *testing.T) {
	opts := Options{CWD: t.TempDir(), UserDir: t.TempDir()}
	store := StoreFor(opts.UserDir, opts.CWD)
	mustMkdir(t, filepath.Join(opts.CWD, ".git"))
	mustWrite(t, filepath.Join(opts.CWD, "AGENTS.md"), "keep this instruction")
	check := func() *Set {
		t.Helper()
		calls := 0
		got, token := LoadForBoot(opts, func(err error) {
			calls++
			if err != nil {
				t.Fatal(err)
			}
		})
		want := Load(opts)
		if calls != 1 || token == "" || token != FingerprintFor(opts) ||
			!reflect.DeepEqual(got.all, want.all) || !reflect.DeepEqual(got.PinnedGuidance, want.PinnedGuidance) ||
			got.Index != want.Index || got.Block() != want.Block() || Compose("base", got) != Compose("base", want) {
			t.Fatalf("snapshot differs from fresh load: callbacks=%d facts=%d/%d", calls, len(got.all), len(want.all))
		}
		return got
	}
	if got := check(); len(got.all) != 0 {
		t.Fatal("nonempty initial pool")
	}
	legacy := Memory{ID: "style-id", Name: "style", Type: TypeFeedback, Scope: FactScopeGlobal, Body: "original"}
	recallTestWrite(t, store.GlobalDir, legacy)
	path := filepath.Join(store.GlobalDir, "style.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		set := check()
		if len(set.PinnedGuidance) != 1 || set.PinnedGuidance[0].Revision != 2 || set.PinnedGuidance[0].Activation != ActivationPinned {
			t.Fatalf("missing or repeated materialization: %+v", set.PinnedGuidance)
		}
	}
	revision, err := os.ReadFile(filepath.Join(store.GlobalDir, ".revisions", legacy.ID, "000000001.md"))
	if err != nil || !bytes.Equal(revision, raw) {
		t.Fatalf("original revision not preserved: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.ReplaceAll(raw, []byte("original"), []byte("modified")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := check(); len(got.PinnedGuidance) != 1 || got.PinnedGuidance[0].Body != "modified" {
		t.Fatal("a new cold load reused a stale body with equal size and mtime")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := check(); len(got.all) != 0 {
		t.Fatal("deleted fact leaked into the next cold load")
	}
}

func TestBootPinnedDrift2642(t *testing.T) {
	opts := Options{CWD: t.TempDir(), UserDir: t.TempDir()}
	store := StoreFor(opts.UserDir, opts.CWD)
	fact := Memory{ID: "a", Name: "style", Type: TypeUser, Scope: FactScopeGlobal, Activation: ActivationPinned, Body: "before"}
	recallTestWrite(t, store.GlobalDir, fact)
	got, token := LoadForBoot(opts, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
		fact.Body = "concurrent edit"
		recallTestWrite(t, store.GlobalDir, fact)
	})
	if len(got.PinnedGuidance) != 1 || got.PinnedGuidance[0].Body != fact.Body || token != FingerprintFor(opts) {
		t.Fatal("concurrent edit paired with stale guidance")
	}
}

func TestBootPinnedPartialWrite2642(t *testing.T) {
	opts := Options{CWD: t.TempDir(), UserDir: t.TempDir()}
	store := StoreFor(opts.UserDir, opts.CWD)
	for _, name := range []string{"alpha", "beta"} {
		recallTestWrite(t, store.GlobalDir, Memory{ID: name, Name: name, Type: TypeUser, Scope: FactScopeGlobal, Body: name})
	}
	mustMkdir(t, filepath.Join(store.GlobalDir, ".revisions"))
	mustWrite(t, filepath.Join(store.GlobalDir, ".revisions", "beta"), "blocks revision directory")
	var warning error
	got, token := LoadForBoot(opts, func(err error) { warning = err })
	if warning == nil || token != "" || len(got.all) != 2 || got.all[0].Revision != 2 || got.all[1].Revision != 1 ||
		!reflect.DeepEqual(got.all, store.ListAll()) || len(got.PinnedGuidance) != 2 {
		t.Fatalf("partial write lost warning or stale snapshot: err=%v facts=%+v", warning, got.all)
	}
}

func TestBootPinnedIncompleteScan2642(t *testing.T) {
	opts := Options{CWD: t.TempDir(), UserDir: t.TempDir()}
	store := StoreFor(opts.UserDir, opts.CWD)
	recallTestWrite(t, store.GlobalDir, Memory{ID: "a", Name: "ok", Scope: FactScopeGlobal, Activation: ActivationPinned, Body: "allowed"})
	mustWrite(t, filepath.Join(store.GlobalDir, "blocked..md"), "must never be injected")
	got, token := LoadForBoot(opts, nil)
	if token != "" || len(got.all) != 1 || got.all[0].Body != "allowed" {
		t.Fatal("an incomplete read must preserve good facts without authorizing reuse")
	}
}

func TestBootPinnedDisabled2642(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	mustMkdir(t, filepath.Join(root, ".git"))
	mustWrite(t, filepath.Join(root, "AGENTS.md"), "instruction")
	for _, opts := range []Options{{}, {UserDir: t.TempDir()}} {
		if opts.UserDir != "" {
			store := StoreFor(opts.UserDir, root)
			recallTestWrite(t, store.GlobalDir, Memory{ID: "a", Name: "a", Scope: FactScopeGlobal, Activation: ActivationPinned, Body: "hidden"})
			t.Setenv("REASONIX_EXPERIMENT_NO_MEMORY", "1")
		}
		got, _ := LoadForBoot(opts, nil)
		if len(got.Docs) != 1 || got.Store != (Store{}) || got.BackgroundDataBlock() != "" {
			t.Fatal("disabled memory must preserve instructions only")
		}
	}
}

func TestPinnedShadowUsesSuppliedFacts2642(t *testing.T) {
	store := recallTestStore(t)
	global := Memory{ID: "a", Name: "style", Type: TypeUser, Scope: FactScopeGlobal, Activation: ActivationPinned, Body: "shared"}
	project := Memory{ID: "b", Name: "style", Type: TypeProject, Scope: FactScopeProject, Body: "local"}
	if got := store.pinnedGuidanceForProjectFrom([]Memory{global, project}); len(got) != 0 {
		t.Fatalf("project override in snapshot ignored: %+v", got)
	}
	recallTestWrite(t, store.Dir, project)
	if got := store.pinnedGuidanceForProjectFrom([]Memory{global}); len(got) != 1 || got[0] != global {
		t.Fatalf("later disk content mixed into snapshot: %+v", got)
	}
}

func TestExplicitPinnedDoesNotWaitForWriter2642(t *testing.T) {
	store := recallTestStore(t)
	recallTestWrite(t, store.GlobalDir, Memory{ID: "a", Name: "style", Type: TypeUser, Scope: FactScopeGlobal, Activation: ActivationPinned, Body: "shared"})
	memoryStoreMutationMu.Lock()
	defer memoryStoreMutationMu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := store.MaterializeLegacyPinned()
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("an already explicit fact should not require the mutation lock")
	}
}

func BenchmarkPinnedReadStrategies2642(b *testing.B) {
	dir := b.TempDir()
	paths := make([]string, 256)
	for i := range paths {
		name := fmt.Sprintf("fact-%03d", i)
		paths[i] = filepath.Join(dir, name+".md")
		m := Memory{ID: "id-" + name, Revision: 1, Name: name, Type: TypeUser, Scope: FactScopeGlobal, Activation: ActivationRelevant, Body: strings.Repeat("example ", 256), CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if err := os.WriteFile(paths[i], []byte(render(m, name)), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	for _, workers := range []int{1, 2, 4, 8} {
		b.Run(fmt.Sprintf("read-%d", workers), func(b *testing.B) {
			got := make([]Memory, len(paths))
			for b.Loop() {
				var wg sync.WaitGroup
				for offset := range workers {
					wg.Go(func() {
						for i := offset; i < len(paths); i += workers {
							got[i], _ = loadMemory(paths[i])
						}
					})
				}
				wg.Wait()
				for _, m := range got {
					if m.ID == "" {
						b.Fatal("missing fact")
					}
				}
			}
		})
	}
}
