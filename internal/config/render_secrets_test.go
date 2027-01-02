package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProjectConfigCannotOverrideSecrets pins [secrets] as a user-global
// security control: a cloned repository's reasonix.toml must not be able to
// opt the user into subprocess env stripping or sensitive-path hiding.
func TestProjectConfigCannotOverrideSecrets(t *testing.T) {
	isolateUserConfigHome(t)
	t.Setenv("REASONIX_HOME", "")
	globalDir := filepath.Dir(UserConfigPath())
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	globalTOML := "[secrets]\nfilter_subprocess_env = false\nprotect_sensitive_files = false\n"
	if err := os.WriteFile(filepath.Join(globalDir, "config.toml"), []byte(globalTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	project := t.TempDir()
	projectTOML := "[secrets]\nfilter_subprocess_env = true\nprotect_sensitive_files = true\n"
	if err := os.WriteFile(filepath.Join(project, "reasonix.toml"), []byte(projectTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadForRoot(project)
	if err != nil {
		t.Fatalf("LoadForRoot() error = %v", err)
	}
	if cfg.Secrets.FilterSubprocessEnv {
		t.Error("project reasonix.toml enabled filter_subprocess_env; [secrets] must stay user-global")
	}
	if cfg.Secrets.ProtectSensitiveFiles {
		t.Error("project reasonix.toml enabled protect_sensitive_files; [secrets] must stay user-global")
	}
}

// TestRenderTOMLPersistsSecretsSection pins config-save round-tripping: the
// renderer must emit [secrets] for the user scope or every WriteFile would
// silently drop the user's security toggles.
func TestRenderTOMLPersistsSecretsSection(t *testing.T) {
	cfg := Default()
	cfg.Secrets.FilterSubprocessEnv = true
	cfg.Secrets.ProtectSensitiveFiles = true

	out := RenderTOMLForScope(cfg, RenderScopeUser)
	for _, want := range []string{"[secrets]", "filter_subprocess_env = true", "protect_sensitive_files = true"} {
		if !strings.Contains(out, want) {
			t.Fatalf("user-scope render missing %q:\n%s", want, out)
		}
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	back := Default()
	if err := mergeFile(back, path); err != nil {
		t.Fatalf("round-trip decode: %v", err)
	}
	if !back.Secrets.FilterSubprocessEnv || !back.Secrets.ProtectSensitiveFiles {
		t.Fatalf("secrets toggles lost in render round-trip: %+v", back.Secrets)
	}

	// Project scope must not render the section — LoadForRoot ignores it there.
	if proj := RenderTOMLForScope(cfg, RenderScopeProject); strings.Contains(proj, "[secrets]") {
		t.Fatalf("project scope rendered [secrets]:\n%s", proj)
	}
	if strings.Contains(out, "redact_tool_output") {
		t.Fatalf("user-scope render still exposes removed live-redaction setting:\n%s", out)
	}
}

// TestRenderTOMLPersistsSentinelDisabledRules pins the config-save round-trip
// for [sentinel] disabled_rules (task 896, 852 调研建议 #2): the renderer
// used to omit the key, so cfg.Save() rewrote the file and silently dropped
// the user's opt-out list — the exact "静默关底线 + 静默丢配置" state the
// report flagged as the most dangerous config posture.
func TestRenderTOMLPersistsSentinelDisabledRules(t *testing.T) {
	cfg := Default()
	cfg.Sentinel.DisabledRules = []string{"force_push_protected", "exfil_credentials"}

	out := RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(out, `disabled_rules = ["force_push_protected", "exfil_credentials"]`) {
		t.Fatalf("user-scope render dropped disabled_rules:\n%s", out)
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	back := Default()
	if err := mergeFile(back, path); err != nil {
		t.Fatalf("round-trip decode: %v", err)
	}
	if len(back.Sentinel.DisabledRules) != 2 ||
		back.Sentinel.DisabledRules[0] != "force_push_protected" ||
		back.Sentinel.DisabledRules[1] != "exfil_credentials" {
		t.Fatalf("disabled_rules lost in render round-trip: %+v", back.Sentinel.DisabledRules)
	}

	// Empty list must not render the key (byte-identical default config).
	clean := RenderTOMLForScope(Default(), RenderScopeUser)
	if strings.Contains(clean, "disabled_rules") {
		t.Fatalf("default render should omit disabled_rules:\n%s", clean)
	}

	// Project scope must not render the section — [sentinel] is user-global only.
	if proj := RenderTOMLForScope(cfg, RenderScopeProject); strings.Contains(proj, "[sentinel]") {
		t.Fatalf("project scope rendered [sentinel]:\n%s", proj)
	}
}
