package settingscredentials

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
)

// isolateCredentialStore points the global credentials store at a temp home so
// staging writes never touch the real user .env.
func isolateCredentialStore(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
}

func testProvider(name, apiKeyEnv string) config.ProviderEntry {
	return config.ProviderEntry{
		Name:      name,
		Kind:      "openai",
		BaseURL:   "https://example.invalid/v1",
		Model:     "test-model",
		APIKeyEnv: apiKeyEnv,
	}
}

// Guard pin: every provider declaring the credential is re-pointed at one
// staged env reference and the host grant fires once per provider, in order.
func TestSetProviderCredentialRepointsAllDeclaringProviders(t *testing.T) {
	isolateCredentialStore(t)
	cfg := config.Default()
	if err := cfg.UpsertProvider(testProvider("conn-a", "SHARED_KEY")); err != nil {
		t.Fatal(err)
	}
	if err := cfg.UpsertProvider(testProvider("conn-b", "SHARED_KEY")); err != nil {
		t.Fatal(err)
	}
	if err := cfg.UpsertProvider(testProvider("conn-other", "OTHER_KEY")); err != nil {
		t.Fatal(err)
	}

	var granted []string
	if err := SetProviderCredential(cfg, "SHARED_KEY", " sk-test ", func(name string) {
		granted = append(granted, name)
	}); err != nil {
		t.Fatalf("SetProviderCredential: %v", err)
	}

	envs := map[string]bool{}
	for _, name := range []string{"conn-a", "conn-b", "conn-other"} {
		p, ok := cfg.Provider(name)
		if !ok {
			t.Fatalf("provider %q missing", name)
		}
		envs[p.APIKeyEnv] = true
	}
	if len(envs) != 2 {
		t.Fatalf("declared providers must share one staged env, others keep their own; got %v", envs)
	}
	staged := ""
	for env := range envs {
		if env != "OTHER_KEY" {
			staged = env
		}
	}
	if staged == "" || !strings.HasPrefix(staged, "REASONIX_CONNECTION_") {
		t.Fatalf("staged env reference malformed: %q", staged)
	}
	raw, err := os.ReadFile(filepath.Join(config.UserCredentialsPath()))
	if err != nil {
		t.Fatalf("credentials store unreadable: %v", err)
	}
	if !strings.Contains(string(raw), staged+"=sk-test") {
		t.Fatalf("staged credential missing from store (%s)", staged)
	}
	if len(granted) != 2 || granted[0] != "conn-a" || granted[1] != "conn-b" {
		t.Fatalf("grant order/content = %v, want [conn-a conn-b]", granted)
	}
}

// Guard pin: an env var no connection declares is rejected without staging —
// credentials belong to connections.
func TestSetProviderCredentialRejectsEnvNoConnectionUses(t *testing.T) {
	isolateCredentialStore(t)
	cfg := config.Default()
	if err := cfg.UpsertProvider(testProvider("conn-a", "SHARED_KEY")); err != nil {
		t.Fatal(err)
	}
	err := SetProviderCredential(cfg, "UNBOUND_KEY", "sk-test", nil)
	if err == nil || !strings.Contains(err.Error(), "no connection uses this credential") {
		t.Fatalf("err = %v, want no-connection rejection", err)
	}
}

// Guard pin: every named connection ends up on one shared staged env.
func TestSetConnectionsCredentialPointsConnectionsAtSharedEnv(t *testing.T) {
	isolateCredentialStore(t)
	cfg := config.Default()
	if err := cfg.UpsertProvider(testProvider("conn-a", "OLD_A_KEY")); err != nil {
		t.Fatal(err)
	}
	if err := cfg.UpsertProvider(testProvider("conn-b", "OLD_B_KEY")); err != nil {
		t.Fatal(err)
	}
	if err := SetConnectionsCredential(cfg, []string{"conn-a", "conn-b"}, "sk-shared"); err != nil {
		t.Fatalf("SetConnectionsCredential: %v", err)
	}
	pa, _ := cfg.Provider("conn-a")
	pb, _ := cfg.Provider("conn-b")
	if pa.APIKeyEnv == "" || pa.APIKeyEnv != pb.APIKeyEnv {
		t.Fatalf("connections must share one env, got %q vs %q", pa.APIKeyEnv, pb.APIKeyEnv)
	}
	raw, err := os.ReadFile(config.UserCredentialsPath())
	if err != nil {
		t.Fatalf("credentials store unreadable: %v", err)
	}
	if !strings.Contains(string(raw), pa.APIKeyEnv+"=sk-shared") {
		t.Fatalf("shared credential missing from store (%s)", pa.APIKeyEnv)
	}
}

// Guard pin: unknown connection names are rejected before anything is staged.
func TestSetConnectionsCredentialUnknownProviderFails(t *testing.T) {
	isolateCredentialStore(t)
	cfg := config.Default()
	if err := cfg.UpsertProvider(testProvider("conn-a", "OLD_A_KEY")); err != nil {
		t.Fatal(err)
	}
	err := SetConnectionsCredential(cfg, []string{"conn-a", "ghost"}, "sk-shared")
	if err == nil || !strings.Contains(err.Error(), `unknown provider "ghost"`) {
		t.Fatalf("err = %v, want unknown-provider rejection", err)
	}
	pa, _ := cfg.Provider("conn-a")
	if pa.APIKeyEnv != "OLD_A_KEY" {
		t.Fatalf("rejected edit must leave the connection untouched, got %q", pa.APIKeyEnv)
	}
}

// Guard pin: an empty names list is rejected.
func TestSetConnectionsCredentialRequiresAtLeastOneProvider(t *testing.T) {
	isolateCredentialStore(t)
	cfg := config.Default()
	err := SetConnectionsCredential(cfg, nil, "sk-shared")
	if err == nil || !strings.Contains(err.Error(), "at least one provider is required") {
		t.Fatalf("err = %v, want empty-list rejection", err)
	}
}
