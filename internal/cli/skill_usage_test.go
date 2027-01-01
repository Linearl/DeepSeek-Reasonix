package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/config"
	"reasonix/internal/contracts"
	"reasonix/internal/skill"
)

func init() {
	contracts.Register("tl2613-review", func(cfg contracts.Config) (contracts.Provider, error) {
		turn := testutil.Turn{Text: "review complete"}
		if cfg.Model == "fail" {
			turn = testutil.Turn{StreamError: errors.New("fixture review failure")}
		}
		return testutil.NewMock(cfg.Name, turn), nil
	})
}

func TestSkillUsageReviewCLI(t *testing.T) {
	home := isolateCLIConfigHome(t)
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	root := mustGetwd(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_DIR", filepath.Join(root, ".git"))
	t.Setenv("GIT_WORK_TREE", root)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(root, ".git", "index"))
	runGitForTest(t, root, "init", "--quiet")
	// A tree is enough for git diff HEAD. Never create a commit.
	tree, err := exec.CommandContext(context.Background(), "git", "write-tree").Output()
	if err != nil {
		t.Fatal(err)
	}
	writeFileForTest(t, filepath.Join(root, ".git", "HEAD"), strings.TrimSpace(string(tree))+"\n")
	writeFileForTest(t, filepath.Join(root, "reasonix.toml"), `
default_model = "ok"
[[providers]]
name = "ok"
kind = "tl2613-review"
base_url = "http://127.0.0.1:1"
model = "ok"
[[providers]]
name = "fail"
kind = "tl2613-review"
base_url = "http://127.0.0.1:1"
model = "fail"
`)
	// Start an empty history, as if a desktop controller had already run.
	store := skill.New(skill.Options{ProjectRoot: root, HomeDir: home})
	store.ConfigureUsage(config.StatsDir(), "desktop")
	if diff, err := getReviewDiff("", ""); err != nil || diff != "" {
		t.Fatalf("empty fixture diff: %v", err)
	}
	if code := Run([]string{"review"}, "test"); code != 0 {
		t.Fatal("empty review", code)
	}
	writeFileForTest(t, filepath.Join(root, "sample.txt"), "change\n")
	runGitForTest(t, root, "add", "sample.txt")
	if diff, err := getReviewDiff("", ""); err != nil || !strings.Contains(diff, "change") {
		t.Fatalf("missing diff: %v", err)
	}
	for i, model := range []string{"ok", "fail"} {
		if code := Run([]string{"review", "--model", model}, "test"); code != i {
			t.Fatalf("review %s returned %d", model, code)
		}
	}
	history, err := store.UsageHistory(config.StatsDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var calls []skill.UsageRecord
	for _, item := range history.Items {
		if item.Name == "review" && item.Scope == "builtin" {
			calls = append(calls, item.Calls...)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("review after empty, success and failure: got %d calls, want 2", len(calls))
	}
	for i, c := range calls {
		if c.Host != "cli" || c.Trigger != "explicit" || c.Form != "subagent" || c.Result != []string{"success", "failure"}[i] {
			t.Fatalf("review %+v", c)
		}
	}
}
