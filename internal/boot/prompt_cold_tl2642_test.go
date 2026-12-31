package boot

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/memory"
	"reasonix/internal/plugin"
	"reasonix/internal/skill"
)

func TestBootPinnedAndSkillViews2642(t *testing.T) {
	isolateConfigHome(t)
	root := robustTempDir(t)
	writeFile(t, root, ".git/HEAD", "ref: refs/heads/test\n")
	t.Chdir(root)
	registerBootTokenProfileTestProvider()
	setBootTokenProfileTestProvider(t, testutil.NewMock("cold-prompt", testutil.Turn{Text: "ok"}))
	writeFile(t, root, "reasonix.toml", mcpCapabilityTestProviderConfig+fmt.Sprintf(`
[skills]
disabled_skills = ["hidden"]
excluded_paths = [%q]
`, filepath.Join(root, ".agents", "skills")))
	writeFile(t, root, ".reasonix/skills/visible.md", "---\ndescription: visible\n---\nbody")
	writeFile(t, root, ".reasonix/skills/hidden.md", "---\ndescription: hidden\n---\nbody")
	writeFile(t, root, ".agents/skills/excluded.md", "---\ndescription: excluded\n---\nbody")
	userDir := config.MemoryUserDir()
	if userDir == "" {
		t.Fatal("missing isolated memory root")
	}
	writeFile(t, userDir, "memory/global/fact.md", tl1683FactFile)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	opts := Options{Sink: event.Discard, MCPHostProfile: plugin.HostProfileInteractive}
	cold, err := BuildRuntime(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cold.Controller.Close)
	if cold.Assembly == nil || cold.Assembly.Memory == nil {
		t.Fatal("missing cold snapshot")
	}
	if got := cold.Assembly.Memory.PinnedGuidance; len(got) != 1 || got[0].Activation != memory.ActivationPinned || got[0].Revision != 2 || got[0].Body != "body" {
		t.Fatalf("expected the post-write pinned snapshot, got %+v", got)
	}
	if enabled := skillNames(cold.Assembly.Skills); !enabled["visible"] || enabled["hidden"] || enabled["excluded"] {
		t.Fatalf("cold model visibility = %v", enabled)
	}
	writeFile(t, root, ".reasonix/skills/added.md", "---\ndescription: added\n---\nbody")
	if all := skillNames(cold.Controller.AllSkills()); !all["added"] || !all["hidden"] || all["excluded"] {
		t.Fatalf("live management visibility = %v", all)
	}
	opts.RuntimeReload = RuntimeReload{ReuseAssembly: cold.Assembly, PreviousPlan: FullReusePlan()}
	hot, err := BuildRuntime(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hot.Controller.Close)
	if hot.Assembly == nil || hot.Assembly.Memory != cold.Assembly.Memory || skillNames(hot.Assembly.Skills)["added"] {
		t.Fatal("unchanged memory and the supplied skill assembly should be reused")
	}
	if live := skillNames(hot.Controller.Skills()); !live["added"] || live["hidden"] || live["excluded"] {
		t.Fatalf("live execution visibility = %v", live)
	}
	for line := range strings.SplitSeq(logs.String(), "\n") {
		if strings.Contains(line, "boot: prompt segments") || strings.Contains(line, "boot: assembly reuse") || strings.Contains(line, "memory: boot pinned scan") {
			t.Log(line)
		}
	}
}

// Each iteration starts without a prior assembly or a skill parse cache.
// The filesystem page cache is left alone.
func BenchmarkPromptCold2642(b *testing.B) {
	root := b.TempDir()
	opts := memory.Options{CWD: filepath.Join(root, "project"), UserDir: filepath.Join(root, "home")}
	store := memory.StoreFor(opts.UserDir, opts.CWD)
	write := func(path, body string) {
		b.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	write(filepath.Join(opts.CWD, ".git", "HEAD"), "ref: refs/heads/test")
	for i := range 256 {
		name := fmt.Sprintf("fact-%03d", i)
		dir, scope, activation := store.Dir, "project", "relevant"
		if i%2 == 0 {
			dir, scope = store.GlobalDir, "global"
		}
		if i == 0 {
			activation = "pinned"
		}
		write(filepath.Join(dir, name+".md"), fmt.Sprintf("---\nid: id-%s\nrevision: 1\nname: %s\nactivation: %s\nmetadata:\n  type: project\n  scope: %s\n---\n\n%s %s", name, name, activation, scope, name, strings.Repeat("sample ", 256)))
	}
	for i := range 96 {
		dir := filepath.Join(opts.CWD, ".reasonix", "skills", fmt.Sprintf("tool-%03d", i))
		write(filepath.Join(dir, "SKILL.md"), "---\ndescription: example\n---\nbody")
		if i%4 == 0 {
			write(filepath.Join(dir, "references", "a.md"), "reference")
			write(filepath.Join(dir, "scripts", "a.py"), "# example")
		}
	}
	if report, err := store.MigrateV2(); err != nil || report.Migrated != 0 {
		b.Fatalf("migrate = %+v, %v", report, err)
	}
	// The control keeps separate reads for pinning and loading, and the
	// management walk. Both arms use the corrected in-memory shadow check.
	for _, mode := range []string{"idle", "contended"} {
		for _, variant := range []string{"separate", "boot"} {
			b.Run(mode+"/"+variant, func(b *testing.B) {
				if mode == "contended" {
					done := make(chan struct{})
					stopped := make(chan struct{})
					go func() {
						defer close(stopped)
						for {
							select {
							case <-done:
								return
							default:
								store.ListAll()
							}
						}
					}()
					defer func() { close(done); <-stopped }()
				}
				var pinned, load, skills time.Duration
				for b.Loop() {
					start := time.Now()
					mark := func(err error) {
						if err != nil {
							b.Fatal(err)
						}
						pinned += time.Since(start)
						start = time.Now()
					}
					var mem *memory.Set
					if variant == "separate" {
						_, err := store.MaterializeLegacyPinned()
						mark(err)
						mem = memory.Load(opts)
						_ = memory.FingerprintFor(opts)
					} else {
						mem, _ = memory.LoadForBoot(opts, mark)
					}
					load += time.Since(start)
					if len(mem.PinnedGuidance) != 1 || strings.Count(mem.Index, "\n") != 256 {
						b.Fatalf("pinned=%d index lines=%d", len(mem.PinnedGuidance), strings.Count(mem.Index, "\n"))
					}
					start = time.Now()
					options := skill.Options{HomeDir: opts.UserDir, ProjectRoot: opts.CWD, DisableBuiltins: true, DisabledNames: []string{"tool-000"}, ParseCache: skill.NewParseCache(), Stderr: io.Discard}
					live := skill.New(options).List()
					options.DisabledNames = nil
					inventory := skill.New(options)
					if len(live) != 95 || (variant == "separate" && len(inventory.List()) != 96) {
						b.Fatal("wrong skill count")
					}
					skills += time.Since(start)
				}
				for key, d := range map[string]time.Duration{"pinned": pinned, "load": load, "skills": skills} {
					b.ReportMetric(float64(d)/float64(b.N)/1e6, key+"-ms/op")
				}
			})
		}
	}
}
