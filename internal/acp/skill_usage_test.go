package acp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/skill"
)

func TestSkillUsageACPAdmission(t *testing.T) {
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	path := filepath.Join(root, ".reasonix", "skills")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "syn-guide.md"), []byte("---\ndescription: test\n---\nfixture body"), 0600); err != nil {
		t.Fatal(err)
	}
	s := skill.New(skill.Options{ProjectRoot: root, HomeDir: home, DisableBuiltins: true})
	s.ConfigureUsage(dir, "cli")
	ctrl := control.New(control.Options{SkillStore: s, Sink: event.Discard})
	sess := &acpSession{ctrl: ctrl}
	text, loaded := (&service{}).resolveSlashPrompt(context.Background(), sess, "/syn-guide")
	if loaded == nil || !strings.Contains(text, "fixture body") {
		t.Fatal("ACP did not prepare the skill")
	}
	r, err := s.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 0 {
		t.Fatalf("preview counted: %+v %v", r, err)
	}
	loaded()
	loaded()
	r, err = s.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 1 {
		t.Fatalf("admission count: %+v %v", r, err)
	}
	if c := r.Items[0].Calls[0]; c.Entry != "acp" || c.Host != "cli" || c.Result != "loaded" || c.Trigger != "explicit" {
		t.Fatalf("ACP call: %+v", c)
	}
}
