package boot

import (
	"slices"
	"testing"

	"github.com/BurntSushi/toml"

	"reasonix/internal/config"
	"reasonix/internal/skill"
)

// tl2626 flips the task-632 default to ON: the general-purpose writer profile
// ships in the default subagent catalogue (nil = on, task 265 pointer
// precedent), and only an explicit false keeps the recorded rollback path.
// featureGatedBuiltinNames feeds skill.Options.DisableBuiltinNames, which
// hides only the shipped built-in — a user-authored skill of the same name
// keeps resolving in every state (asserted in internal/skill). Explicit
// values go through TOML decode so this file compiles against the pre-flip
// bool field and the post-flip *bool pointer alike.
// 破坏即红对偶：旧默认 false 行为回潮（缺省重新 gate）即本测试红。
func TestFeatureGatedBuiltinNamesFollowSwitch(t *testing.T) {
	cfg := &config.Config{}
	if got := featureGatedBuiltinNames(cfg); len(got) != 0 {
		t.Fatalf("tl2626 default (nil): gated builtins = %v, want none — 旧默认 false 回潮即红", got)
	}

	off := &config.Config{}
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = false\n", off); err != nil {
		t.Fatalf("decode explicit false: %v", err)
	}
	if got := featureGatedBuiltinNames(off); !slices.Equal(got, []string{skill.GeneralPurposeProfileName}) {
		t.Fatalf("tl2626 explicit false: gated builtins = %v, want [%s]", got, skill.GeneralPurposeProfileName)
	}

	on := &config.Config{}
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = true\n", on); err != nil {
		t.Fatalf("decode explicit true: %v", err)
	}
	if got := featureGatedBuiltinNames(on); len(got) != 0 {
		t.Fatalf("tl2626 explicit true: gated builtins = %v, want none", got)
	}
}

// The boot-facing store behaves consistently with the gate: by default
// (tl2626) the built-in resolves from the boot-shaped store so a fresh
// install can dispatch it; an explicit false keeps the task-632 posture —
// absent from the model-visible list and unreadable, so task
// profile="general-purpose" and run_skill both bounce at resolution.
func TestGeneralPurposeBuiltinGatedInBootStore(t *testing.T) {
	home := t.TempDir()
	cfg := &config.Config{}
	storeOn := skill.New(skill.Options{
		HomeDir:             home,
		ProjectRoot:         t.TempDir(),
		DisableBuiltinNames: featureGatedBuiltinNames(cfg),
	})
	sk, ok := storeOn.Read(skill.GeneralPurposeProfileName)
	if !ok {
		t.Fatal("tl2626 default: general-purpose must resolve from the boot-shaped store (新装缺省可直接调用)")
	}
	if sk.RunAs != skill.RunSubagent || sk.ReadOnly {
		t.Fatalf("tl2626 default: runAs=%q readOnly=%v, want subagent writer", sk.RunAs, sk.ReadOnly)
	}

	off := &config.Config{}
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = false\n", off); err != nil {
		t.Fatalf("decode explicit false: %v", err)
	}
	storeOff := skill.New(skill.Options{
		HomeDir:             home,
		ProjectRoot:         t.TempDir(),
		DisableBuiltinNames: featureGatedBuiltinNames(off),
	})
	if _, ok := storeOff.Read(skill.GeneralPurposeProfileName); ok {
		t.Fatal("tl2626 explicit false: general-purpose must not resolve (rollback path keeps the task-632 posture)")
	}
}
