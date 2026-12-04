package doctor

import (
	"encoding/json"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
)

func TestRedactHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)        // os.UserHomeDir on unix
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on windows
	sep := string(os.PathSeparator)

	if got := redactHome(home); got != "~" {
		t.Fatalf("home itself: got %q, want ~", got)
	}
	under := filepath.Join(home, "projects", "x")
	if got, want := redactHome(under), "~"+sep+"projects"+sep+"x"; got != want {
		t.Fatalf("under home: got %q, want %q", got, want)
	}
	outside := filepath.Join(t.TempDir(), "elsewhere") // sibling temp, not under home
	if got := redactHome(outside); got != outside {
		t.Fatalf("outside home must be unchanged: got %q", got)
	}
	if got := redactHome(""); got != "" {
		t.Fatalf("empty must stay empty: got %q", got)
	}
}

func TestCollectReportRedactsSecrets(t *testing.T) {
	t.Setenv("REASONIX_TEST_SECRET", "sk-live-secret")

	cfg := config.Default()
	cfg.DefaultModel = "custom"
	cfg.Providers = []config.ProviderEntry{{
		Name:      "custom",
		Kind:      "openai",
		BaseURL:   "https://api.example.com/v1?token=secret-query",
		Model:     "model-a",
		APIKeyEnv: "REASONIX_TEST_SECRET",
	}}
	cfg.Plugins = []config.PluginEntry{{
		Name:    "remote",
		Type:    "http",
		URL:     "https://mcp.example.com/path?api_key=secret-query",
		Headers: map[string]string{"Authorization": "Bearer sk-live-secret"},
	}}
	cfg.Network = config.NetworkConfig{
		ProxyMode: "custom",
		Proxy: config.NetworkProxyConfig{
			Type:     "socks5",
			Server:   "proxy.example.com",
			Port:     1080,
			Username: "proxy-user",
			Password: "proxy-secret",
		},
	}

	report := Collect(Options{Version: "test-version", Config: cfg})
	text := RenderText(report)
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	combined := text + "\n" + string(raw)

	for _, secret := range []string{"sk-live-secret", "secret-query", "Authorization", "proxy-secret"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("doctor report leaked %q:\n%s", secret, combined)
		}
	}
	if !strings.Contains(combined, "api.example.com") || !strings.Contains(combined, "mcp.example.com") {
		t.Fatalf("doctor report should keep useful host diagnostics:\n%s", combined)
	}
}

func TestCollectReportDoesNotRequireAPIKey(t *testing.T) {
	t.Setenv("REASONIX_HOME", filepath.Join(t.TempDir(), "reasonix"))
	t.Setenv("DEEPSEEK_API_KEY", "")

	cfg := config.Default()
	report := Collect(Options{Version: "1.2.3", Config: cfg})
	text := RenderText(report)

	if report.Version != "1.2.3" {
		t.Fatalf("version = %q, want 1.2.3", report.Version)
	}
	if len(report.Providers) == 0 {
		t.Fatal("expected built-in providers in report")
	}
	if report.Providers[0].KeyPresent {
		t.Fatal("provider key should be reported missing when env is empty")
	}
	if !strings.Contains(text, "reasonix 1.2.3 doctor") {
		t.Fatalf("text report missing header:\n%s", text)
	}
	if !strings.Contains(text, "missing") {
		t.Fatalf("text report should mention missing key state:\n%s", text)
	}
}

func TestCollectRecoveryLifecycleAggregatesWithoutLeakingSessionData(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "private-session.conflicts.jsonl")
	body := strings.Join([]string{
		`{"outcome":"forked_recovery_branch","occurrence":1,"topic_title":"secret title","path":"/private/user/session.jsonl"}`,
		`{"outcome":"forked_file_lock_recovery","existing_recovery":true,"occurrence":2,"repeated_in_process":true,"preview":"secret message"}`,
		`{"outcome":"adopted_newer_disk_transcript","occurrence":3,"repeated_in_process":true}`,
		`{"outcome":"classified_covered"}`,
		`{"outcome":"classified_adopted"}`,
		`{"outcome":"classified_preferred"}`,
		`{"outcome":"classified_diverged"}`,
		`{"outcome":"cleanup_moved"}`,
		`{"outcome":"cleanup_kept"}`,
		`{"outcome":"cleanup_skipped_in_use"}`,
		`{"outcome":"cleanup_revalidation_failed"}`,
		`not-json`,
	}, "\n") + "\n"
	if err := os.WriteFile(logPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	report := collectSessions(dir, []string{dir})
	if report.Recovery.Events != 11 || report.Recovery.PhysicalVersionsCreated != 1 ||
		report.Recovery.DiskAdoptions != 1 || report.Recovery.ShutdownRecoveries != 1 ||
		report.Recovery.RepeatedEvents != 2 || report.Recovery.MaxTopicOccurrences != 3 ||
		report.Recovery.ClassifiedCovered != 1 || report.Recovery.ClassifiedAdopted != 1 ||
		report.Recovery.ClassifiedPreferred != 1 || report.Recovery.ClassifiedDiverged != 1 ||
		report.Recovery.CleanupMoved != 1 || report.Recovery.CleanupKept != 1 ||
		report.Recovery.CleanupSkippedInUse != 1 || report.Recovery.CleanupRevalidationFailed != 1 ||
		report.Recovery.InvalidRecords != 1 {
		t.Fatalf("recovery lifecycle = %+v", report.Recovery)
	}
	// tl1323: a clean tree must not carry failure traces either — the new
	// counters stay zero so they only ever fire on genuinely unread input.
	if report.Recovery.UnreadEntries != 0 || report.Recovery.ScanAborts != 0 {
		t.Fatalf("clean tree must not report unread/aborted: %+v", report.Recovery)
	}
	raw, err := json.Marshal(report.Recovery)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret title", "secret message", "/private/user", "private-session"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("aggregate recovery diagnostics leaked %q: %s", secret, raw)
		}
	}
}

// tl1323 回归钉：walk/open/scan 失败不再静默——留痕计数必须亮出来，半读的
// 树不能再冒充全零健康普查。
//   - 超 64KiB 的行会让 bufio.Scanner 提前停（audit 点名的静默截断）：
//     已读到的合法记录照常计数，ScanAborts 必须 = 1；
//   - 打不开的冲突日志（这里直接以不存在路径驱动单文件助手）计 UnreadEntries。
func TestCollectRecoveryLifecycleTracesUnreadAndAbortedScans(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "truncated-session.conflicts.jsonl")
	body := `{"outcome":"classified_covered"}` + "\n" + strings.Repeat("x", 128*1024) + "\n" +
		`{"outcome":"cleanup_moved"}` + "\n"
	if err := os.WriteFile(logPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	report := collectSessions(dir, []string{dir})
	if report.Recovery.Events != 1 {
		t.Fatalf("records before the over-long line must still count, events = %d (%+v)", report.Recovery.Events, report.Recovery)
	}
	if report.Recovery.ScanAborts != 1 {
		t.Fatalf("scan stopped by the 64KiB line must surface, scan_aborts = %d (%+v)", report.Recovery.ScanAborts, report.Recovery)
	}
	if report.Recovery.UnreadEntries != 0 {
		t.Fatalf("the truncated log opened fine, unread_entries = %d (%+v)", report.Recovery.UnreadEntries, report.Recovery)
	}

	// 后半段记录因扫描中止丢失——这个缺口必须可归因，而不是装作没读过。
	if report.Recovery.CleanupMoved != 0 {
		t.Fatalf("record after the abort must not be counted: %+v", report.Recovery)
	}

	var helperReport RecoveryLifecycleReport
	countRecoveryLifecycleFile(filepath.Join(dir, "vanished.conflicts.jsonl"), &helperReport, map[string]bool{})
	if helperReport.UnreadEntries != 1 {
		t.Fatalf("unopenable conflict log must count as unread entry: %+v", helperReport)
	}
}

func TestRenderTextSurfacesWarningsUpTop(t *testing.T) {
	text := RenderText(Report{Warnings: []string{"config reasonix.toml: parse boom"}})
	w := strings.Index(text, "parse boom")
	if w < 0 {
		t.Fatalf("warning missing from report:\n%s", text)
	}
	if p := strings.Index(text, "\nproviders\n"); p >= 0 && w > p {
		t.Fatalf("warning should appear before the providers section, not buried below:\n%s", text)
	}
}

func TestRenderTextFlagsUnavailableSandboxAsFailClosed(t *testing.T) {
	inactive := RenderText(Report{Sandbox: SandboxReport{Bash: "enforce", Available: false}})
	if !strings.Contains(inactive, "bash execution is refused") {
		t.Fatalf("enforce without an OS sandbox should report fail-closed bash behavior:\n%s", inactive)
	}
	if strings.Contains(inactive, "runs unconfined") {
		t.Fatalf("enforce without an OS sandbox should not claim bash runs unconfined:\n%s", inactive)
	}

	active := RenderText(Report{Sandbox: SandboxReport{Bash: "enforce", Available: true}})
	if strings.Contains(active, "bash execution is refused") {
		t.Fatalf("enforce with an OS sandbox should not be flagged unavailable:\n%s", active)
	}
}

// TestCollectFlagsIgnoredEnforceConfig pins the visibility contract for the
// platform force-off: when the config file says enforce but the effective mode
// resolves to off (Windows), doctor must say so in both the warnings list and
// the sandbox bash line instead of silently reporting "off".
func TestCollectFlagsIgnoredEnforceConfig(t *testing.T) {
	t.Setenv("REASONIX_HOME", filepath.Join(t.TempDir(), "reasonix"))

	cfg := config.Default()
	cfg.Sandbox.Bash = "enforce"
	report := Collect(Options{Version: "test", Config: cfg})

	ignored := cfg.BashMode() == "off"
	if report.Sandbox.BashConfigIgnored != ignored {
		t.Fatalf("BashConfigIgnored = %v, want %v (BashMode %q)", report.Sandbox.BashConfigIgnored, ignored, cfg.BashMode())
	}

	text := RenderText(Report{Sandbox: SandboxReport{Bash: "off", BashConfigIgnored: true}})
	if !strings.Contains(text, `config requests "enforce", ignored`) {
		t.Fatalf("ignored enforce should be flagged on the bash line:\n%s", text)
	}
	plain := RenderText(Report{Sandbox: SandboxReport{Bash: "off"}})
	if strings.Contains(plain, "ignored") {
		t.Fatalf("plain off must not claim the config was ignored:\n%s", plain)
	}
}

func TestHomeIsolationWarningDetectsMismatch(t *testing.T) {
	// Prefer a synthetic mismatch without requiring root privileges.
	acct, err := user.Current()
	if err != nil || acct == nil || strings.TrimSpace(acct.HomeDir) == "" {
		t.Skip("account home unavailable")
	}
	t.Setenv("REASONIX_HOME", "")
	serviceHome := filepath.Join(t.TempDir(), "service-home")
	t.Setenv("HOME", serviceHome)
	t.Setenv("USERPROFILE", serviceHome)
	got := homeIsolationWarning()
	if got == "" {
		t.Fatal("expected HOME mismatch warning")
	}
	if !strings.Contains(got, "REASONIX_HOME") {
		t.Fatalf("warning = %q, want REASONIX_HOME guidance", got)
	}
	// Shareable output must not embed either absolute home path.
	if strings.Contains(got, serviceHome) || strings.Contains(got, acct.HomeDir) {
		t.Fatalf("warning leaked a home path: %q", got)
	}
	t.Setenv("REASONIX_HOME", t.TempDir())
	if got := homeIsolationWarning(); got != "" {
		t.Fatalf("REASONIX_HOME set should silence warning, got %q", got)
	}
}

// tl1173s2 落点②：doctor 报告标注会话日志形态——每个会话的 events 侧车要么是
// 扁平 schema-1（现役默认），要么是 schema-2 封存残留（tl1227 读退役后读
// 路径只服务扁平 JSONL）。报告只给聚合计数（schema2_logs），不带任何路径。
func TestCollectSessionsReportsLogFormatDAGLeftovers(t *testing.T) {
	dir := t.TempDir()
	writeLog := func(name, head string) {
		t.Helper()
		body := head + "\n" + `{"schema_version":1,"type":"append","at":"2026-01-01T00:00:00Z","message_index":1,"messages":[]}` + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeLog("flat-one.events.jsonl", `{"schema_version":1,"type":"replace","at":"2026-01-01T00:00:00Z","message_index":0,"messages":[]}`)
	writeLog("sealed-schema2.events.jsonl", `{"schema_version":2,"type":"dag_append","at":"2026-01-01T00:00:00Z"}`)
	writeLog("flat-two.events.jsonl", `{"schema_version":1,"type":"append","at":"2026-01-01T00:00:00Z","message_index":0,"messages":[]}`)

	report := collectSessions(dir, []string{dir})
	if report.Schema2Logs != 1 {
		t.Fatalf("Schema2Logs = %d, want 1 (one sealed schema-2 leftover among flat logs)", report.Schema2Logs)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"flat-one", "sealed-schema2", "flat-two", dir} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("log-format marker leaked a machine-local name %q: %s", secret, raw)
		}
	}

	text := RenderText(Report{Sessions: SessionsReport{Schema2Logs: report.Schema2Logs}})
	if !strings.Contains(text, "log format   schema2:1") {
		t.Fatalf("text report missing the log format line:\n%s", text)
	}
	if !strings.Contains(text, "flat JSONL") {
		t.Fatalf("log format line should say reads serve the flat JSONL:\n%s", text)
	}

	allFlat := RenderText(Report{Sessions: SessionsReport{}})
	if !strings.Contains(allFlat, "log format   schema2:0") {
		t.Fatalf("all-flat dir should read schema2:0:\n%s", allFlat)
	}
}

// TestCollectRecoveryLifecycleMatchesForkCensusAcrossWorkspaces pins the
// two-caliber contract on one disk: the old sessions.recovery lifecycle stats
// and the tl1443 fork census share the same scan roots (global + every
// project's session dir), the same descent rule and the same line dedup, so
// Events == census Records and PhysicalVersionsCreated == census Forks. The
// fixture's unique lines live under projects/ and inside deep .trash and
// .pre-repair-* copies — exactly the shapes the old global-only scan without
// dedup miscounted (it read 4 events while the census read 206 records on the
// machine that surfaced this).
func TestCollectRecoveryLifecycleMatchesForkCensusAcrossWorkspaces(t *testing.T) {
	global, project := writeDeepForkFixture(t)
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "projects", "test-project"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(global, filepath.Join(home, "sessions")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(project, filepath.Join(home, "projects", "test-project", "sessions")); err != nil {
		t.Fatal(err)
	}

	report := Collect(Options{Version: "test", Config: config.Default()})
	recovery, forks := report.Sessions.Recovery, report.Forks
	if forks.SessionDirs != 2 || forks.Records != 5 || forks.Forks != 3 {
		t.Fatalf("census = %+v, want 2 dirs / 5 records / 3 forks", forks)
	}
	if recovery.Events != 5 || recovery.PhysicalVersionsCreated != 3 || recovery.InvalidRecords != 0 {
		t.Fatalf("lifecycle = %+v, want 5 events / 3 versions / 0 invalid", recovery)
	}
	if recovery.Events != forks.Records || recovery.PhysicalVersionsCreated != forks.Forks {
		t.Fatalf("calibers disagree: lifecycle events=%d versions=%d vs census records=%d forks=%d",
			recovery.Events, recovery.PhysicalVersionsCreated, forks.Records, forks.Forks)
	}
	text := RenderText(report)
	if !strings.Contains(text, "shutdown recoveries (all workspaces") {
		t.Fatalf("lifecycle line must be marked all-workspaces:\n%s", text)
	}
}
