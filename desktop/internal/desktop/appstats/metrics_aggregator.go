package appstats

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/recovery"
	"reasonix/internal/turnevent"
)

// metrics_aggregator.go is the aggregate desktop-metrics flush (tl2079: migrated
// verbatim from root metrics_app.go — zero behavior change, only exported
// spelling at the package boundary): anonymous (signal, bucket) counters
// observed from the event stream and safe desktop preference snapshots, POSTed
// once per launch. Never carries content, keys, prompts, paths, or base URLs;
// custom provider/model identifiers are normalized into bounded buckets. Gated
// on config desktop.metrics (default on), dev-skipped.
//
// tl2262: the metrics ingest URL derives from the user-configured
// [telemetry] crash_report_endpoint base. Empty (the default) returns ""
// and every caller treats that as "POST nothing" — the upstream
// crash.reasonix.io endpoint is NXDOMAIN, so a hardcoded URL here was a
// guaranteed dead DNS round-trip.

// MetricsEndpointFromBase maps a configured collection base to the metrics
// ingest URL. Pure; exported to tests. Empty base → empty URL (disabled).
func MetricsEndpointFromBase(base string) string {
	base = strings.TrimSpace(base)
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/v1/metrics"
}

// Endpoint resolves the live metrics ingest URL at send time from the config.
// Test seam: TestMain replaces this func var with a loopback stub.
var Endpoint = func() string {
	cfg, err := config.Load()
	if err != nil {
		return ""
	}
	return MetricsEndpointFromBase(cfg.CrashReportEndpoint())
}

const PendingFile = "metrics-pending.json"
const PostTimeout = 8 * time.Second

var statusCodePattern = regexp.MustCompile(`status (\d{3})`)
var PendingMu sync.Mutex

type Counters map[string]map[string]int // signal -> bucket -> count

func (c Counters) Add(signal, bucket string, n int) {
	if c[signal] == nil {
		c[signal] = map[string]int{}
	}
	c[signal][bucket] += n
}

func (c Counters) Merge(other Counters) {
	for sig, buckets := range other {
		for b, n := range buckets {
			c.Add(sig, b, n)
		}
	}
}

// Aggregator accumulates one session's (signal, bucket) counts and merges them
// into a pending file that the launch flush drains on the next launch. The
// build-injected desktop version is pinned at construction (root main.version
// stays the ldflags single source).
type Aggregator struct {
	Path    string
	mu      sync.Mutex
	c       Counters
	version string
}

func NewAggregator(configDir string, version string) *Aggregator {
	return &Aggregator{Path: filepath.Join(configDir, PendingFile), c: Counters{}, version: version}
}

func (m *Aggregator) Inc(signal, bucket string) {
	m.Add(signal, bucket, 1)
}

func (m *Aggregator) Add(signal, bucket string, n int) {
	if n <= 0 {
		return
	}
	m.mu.Lock()
	m.c.Add(signal, bucket, n)
	m.mu.Unlock()
}

func boolBucket(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func statusBarItemsCountBucket(n int) string {
	if n < 0 {
		n = 0
	}
	return "n_" + strconv.Itoa(n)
}

func countBucket(n int) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n == 0:
		return "n_0"
	case n == 1:
		return "n_1"
	case n <= 3:
		return "n_2_3"
	case n <= 5:
		return "n_4_5"
	default:
		return "n_6_plus"
	}
}

func knownBucket(value string, allowed ...string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if slices.Contains(allowed, value) {
		return value
	}
	return "other"
}

func knownBucketDefault(value, def string, allowed ...string) string {
	if strings.TrimSpace(value) == "" {
		value = def
	}
	return knownBucket(value, allowed...)
}

func MetricBucket(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "default"
	}
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "other"
	}
	if len(out) > 96 {
		return out[:96]
	}
	return out
}

func metricsOfficialProviderHost(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func officialProviderBucket(e *config.ProviderEntry) string {
	if e == nil {
		return ""
	}
	switch config.CanonicalDesktopOfficialProviderName(e.Name) {
	case "deepseek":
		if metricsOfficialProviderHost(e.BaseURL) == "api.deepseek.com" {
			return "deepseek"
		}
	case "mimo-api":
		if metricsOfficialProviderHost(e.BaseURL) == "api.xiaomimimo.com" {
			return "mimoapi"
		}
	case "mimo-token-plan":
		if metricsOfficialProviderHost(e.BaseURL) == "token-plan-cn.xiaomimimo.com" {
			return "mimoplan"
		}
	}
	return ""
}

func providerMetricsBucket(e *config.ProviderEntry) string {
	if b := officialProviderBucket(e); b != "" {
		return b
	}
	if e == nil {
		return "unknown"
	}
	return MetricBucket("custom_" + e.Name)
}

func safeModelBucket(c *config.Config, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = c.DefaultModel
	}
	e, ok := c.ResolveModel(ref)
	if !ok {
		return "unresolved"
	}
	provider := providerMetricsBucket(e)
	return MetricBucket(provider + "_" + e.Model)
}

func plannerModelBucket(c *config.Config) string {
	if strings.TrimSpace(c.Agent.PlannerModel) == "" {
		return "off"
	}
	return safeModelBucket(c, c.Agent.PlannerModel)
}

func safeProviderAccessBucket(c *config.Config, name string) string {
	if p, ok := c.Provider(name); ok {
		return providerMetricsBucket(p)
	}
	return MetricBucket("custom_" + name)
}

func (m *Aggregator) ObserveSettingsSnapshot(c *config.Config) {
	if c == nil {
		return
	}
	lang := c.DesktopLanguage()
	if lang == "" {
		lang = "auto"
	}
	themeStyle := c.DesktopThemeStyle()
	if themeStyle == "" {
		themeStyle = "default"
	}
	m.Inc("settings_language", lang)
	m.Inc("client_surface", "desktop")
	m.Inc("client_version", MetricBucket(m.version))
	m.Inc("settings_desktop_layout", c.DesktopLayoutStyle())
	m.Inc("settings_theme", c.DesktopTheme())
	m.Inc("settings_theme_style", themeStyle)
	m.Inc("settings_close_behavior", c.DesktopCloseBehavior())
	m.Inc("settings_display_mode", c.DesktopDisplayMode())
	m.Inc("settings_status_bar_style", c.DesktopStatusBarStyle())
	m.Inc("settings_status_bar_items_count", statusBarItemsCountBucket(len(c.DesktopStatusBarItems())))
	m.Inc("settings_check_updates", boolBucket(c.DesktopCheckUpdates()))
	m.Inc("settings_default_model", safeModelBucket(c, c.DefaultModel))
	m.Inc("settings_planner_model", plannerModelBucket(c))
	m.Inc("settings_subagent_model", safeModelBucket(c, c.Agent.SubagentModel))
	m.Inc("settings_subagent_effort", knownBucketDefault(c.Agent.SubagentEffort, "auto", "auto", "low", "medium", "high", "xhigh", "max", "off"))
	m.Inc("settings_reasoning_language", config.NormalizeReasoningLanguage(c.Agent.ReasoningLanguage))
	m.Inc("settings_provider_count", countBucket(len(c.Providers)))
	m.Inc("settings_provider_access_count", countBucket(len(c.Desktop.ProviderAccess)))
	for _, name := range c.Desktop.ProviderAccess {
		m.Inc("settings_provider_access", safeProviderAccessBucket(c, name))
	}
	m.observeBotSettingsSnapshot(c)
}

func (m *Aggregator) observeBotSettingsSnapshot(c *config.Config) {
	bot := c.Bot
	m.Inc("settings_bot_enabled", boolBucket(bot.Enabled))
	m.Inc("settings_bot_model", safeModelBucket(c, bot.Model))
	m.Inc("settings_bot_tool_approval", knownBucketDefault(bot.ToolApprovalMode, "ask", "ask", "auto", "yolo"))
	m.Inc("settings_bot_allowlist", boolBucket(bot.Allowlist.Enabled))
	m.Inc("settings_bot_allow_all", boolBucket(bot.Allowlist.AllowAll))
	m.Inc("settings_bot_qq_enabled", boolBucket(bot.QQ.Enabled))
	m.Inc("settings_bot_feishu_enabled", boolBucket(bot.Feishu.Enabled))
	m.Inc("settings_bot_weixin_enabled", boolBucket(bot.Weixin.Enabled))
	m.Inc("settings_bot_connection_count", countBucket(len(bot.Connections)))
	for _, conn := range bot.Connections {
		provider := knownBucket(conn.Provider, "qq", "feishu", "weixin")
		m.Inc("settings_bot_connection_provider", provider)
		m.Inc("settings_bot_connection_enabled", boolBucket(conn.Enabled))
		m.Inc("settings_bot_connection_status", knownBucket(conn.Status, "disconnected", "pending", "connected", "error"))
		m.Inc("settings_bot_connection_model", safeModelBucket(c, conn.Model))
		m.Inc("settings_bot_connection_approval", knownBucketDefault(conn.ToolApprovalMode, "default", "default", "ask", "auto", "yolo"))
	}
}

// Observe maps one event to counter increments, reading only enumerated facts
// (finish reason, error class, cache-hit bucket) — never message text.
func (m *Aggregator) Observe(e event.Event) {
	switch e.Kind {
	case event.Usage:
		if e.Usage == nil {
			return
		}
		if e.Usage.FinishReason != "" {
			m.Inc("finish_reason", e.Usage.FinishReason)
		}
		if e.Usage.CacheHitTokens+e.Usage.CacheMissTokens > 0 {
			m.Inc("cache_hit", cacheBucket(e.Usage.CacheHitTokens, e.Usage.CacheMissTokens))
		}
	case event.TurnDone:
		m.Inc("turns", "total")
		if e.Err != nil && e.Outcome != event.TurnOutcomeRecoveryPaused && e.Outcome != event.TurnOutcomeCompletionUncertain && e.Outcome != event.TurnOutcomeIncompleteRead {
			m.Inc("provider_error", ErrorClass(e.Err.Error()))
		}
	case event.ToolResult:
		if e.Tool.Err != "" {
			m.Inc("tool_error", toolErrorClass(e.Tool.Err))
		}
	case event.CompactionDone:
		m.Inc("compaction", "total")
	case event.Notice:
		if e.Code == event.NoticeCodeEmptyFinal || strings.HasPrefix(e.Detail, "empty final answer blocked") {
			m.Inc("empty_final", "total")
		}
		// tl1707: malformed tool-call markup detections — the observability
		// face for the family issue (#103). Detection and the single re-ask
		// round are counted separately (the codes are split for searchability).
		if e.Code == event.NoticeCodeMalformedToolCall {
			m.Inc("malformed_tool_call", "total")
		}
		if e.Code == event.NoticeCodeMalformedToolCallRetry {
			m.Inc("malformed_tool_call_retry", "total")
		}
	}
}

func (m *Aggregator) ObserveSubagentLifecycle(info event.SubagentLifecycleInfo) {
	phase := knownBucket(info.Phase, "child_created", "child_running", "child_completed", "child_partial", "child_failed", "child_cancelled", "child_resume")
	status := knownBucket(info.Status, "queued", "running", "completed", "partial", "failed", "cancelled")
	m.Inc("subagent_lifecycle", phase+"_"+status)
	if info.ErrorCode != "" {
		m.Inc("subagent_error", knownBucket(info.ErrorCode, "completion_uncertain", "final_readiness", "review_unavailable", "max_steps", "incomplete_read", "provider_connection", "subagent_error"))
	}
	if info.Retryable {
		m.Inc("subagent_retryable", "yes")
	} else {
		m.Inc("subagent_retryable", "no")
	}
}

func EventRequiresPersist(e event.Event) bool {
	return e.Kind == event.TurnDone
}

func cacheBucket(hit, miss int) string {
	pct := float64(hit) / float64(hit+miss) * 100
	switch {
	case pct < 50:
		return "0_50"
	case pct < 80:
		return "50_80"
	case pct < 95:
		return "80_95"
	case pct < 99:
		return "95_99"
	default:
		return "99_100"
	}
}

// badRequestReason separates the 400s that need different fixes. Every arm
// returns a fixed label matched against a fixed substring, so nothing the
// provider echoed back can reach the bucket — the same constraint ErrorClass
// works under. Unrecognized shapes stay plain http_400 rather than guessing.
func badRequestReason(low string) string {
	switch {
	case strings.Contains(low, "image_url"), strings.Contains(low, "unknown variant"):
		return "content"
	case strings.Contains(low, "is not of type"), strings.Contains(low, "invalid schema for function"):
		return "schema"
	case strings.Contains(low, "thinking") && strings.Contains(low, "passed back"):
		return "reasoning_replay"
	case strings.Contains(low, "thinking") && (strings.Contains(low, "expected a boolean") || strings.Contains(low, "invalid type")):
		return "thinking_shape"
	case strings.Contains(low, "context length"), strings.Contains(low, "maximum context"), strings.Contains(low, "too long"):
		return "context_length"
	case strings.Contains(low, "tool_calls"), strings.Contains(low, "missing field name"):
		return "tool_calls"
	}
	return ""
}

// ErrorClass extracts only the failure category — never the message itself, which
// can echo request content back from a provider.
func ErrorClass(msg string) string {
	if mm := statusCodePattern.FindStringSubmatch(msg); mm != nil {
		switch code := mm[1]; {
		case code == "400":
			if reason := badRequestReason(strings.ToLower(msg)); reason != "" {
				return "http_400_" + reason
			}
			return "http_400"
		case code == "401" || code == "403":
			return "http_401"
		case code == "429":
			return "http_429"
		case code[0] == '5':
			return "http_5xx"
		}
	}
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "authorization cancelled"):
		return "authorization_cancelled"
	case strings.Contains(low, "authorization failed"):
		return "authorization_failed"
	case strings.Contains(low, "package manager busy"):
		return "package_manager_busy"
	case strings.Contains(low, "package install failed"):
		return "package_install_failed"
	case strings.Contains(low, "package verify failed"), strings.Contains(low, "signature verification failed"):
		return "package_verify_failed"
	case strings.Contains(low, "reset"), strings.Contains(low, "interrupt"), strings.Contains(low, "eof"):
		return "stream_interrupted"
	case strings.Contains(low, "timeout"), strings.Contains(low, "deadline"):
		return "timeout"
	default:
		return "other"
	}
}

func toolErrorClass(msg string) string {
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "permission"):
		return "permission"
	case strings.Contains(low, "plan mode"):
		return "planmode"
	case strings.Contains(low, "recovery"):
		return "recovery"
	case strings.Contains(low, "hook"):
		return "hook"
	case strings.Contains(low, "timeout"), strings.Contains(low, "deadline"):
		return "timeout"
	default:
		return "exec"
	}
}

// observeRecoveryMetrics merges content-free recovery counters from a controller
// (failure events, rule/review continues, human prompts/actions, reviewer errors).
func (m *Aggregator) observeRecoveryMetrics(stats recovery.Metrics) {
	if m == nil {
		return
	}
	add := func(signal string, n int64) {
		for range n {
			m.Inc(signal, "total")
		}
	}
	add("recovery_failure", stats.FailureEvents)
	add("recovery_rule_continue", stats.RuleContinues)
	add("recovery_review_continue", stats.ReviewContinues)
	add("recovery_human_prompt", stats.HumanPrompts)
	add("recovery_human_continue", stats.HumanContinues)
	add("recovery_human_revise", stats.HumanRevises)
	add("recovery_review_error", stats.ReviewErrors)
	add("recovery_repeat_prompt", stats.RepeatPrompts)
	if stats.ReviewLatencyCount > 0 {
		avg := stats.ReviewLatencyMsSum / stats.ReviewLatencyCount
		switch {
		case avg < 500:
			m.Inc("recovery_review_latency", "lt_500ms")
		case avg < 2000:
			m.Inc("recovery_review_latency", "lt_2s")
		case avg < 10000:
			m.Inc("recovery_review_latency", "lt_10s")
		default:
			m.Inc("recovery_review_latency", "gte_10s")
		}
	}
}

func ObserveControllerRecoveryMetrics(m *Aggregator, ctrl any) {
	if m == nil || ctrl == nil {
		return
	}
	if drainer, ok := ctrl.(interface {
		DrainRecoveryMetrics() recovery.Metrics
	}); ok {
		m.observeRecoveryMetrics(drainer.DrainRecoveryMetrics())
	}
}

func (m *Aggregator) observeTurnEventMetrics(stats turnevent.MetricsSnapshot) {
	if m == nil {
		return
	}
	m.Add("turn_ledger_stream_raw", "total", int(stats.RawEvents))
	m.Add("turn_ledger_stream_records", "total", int(stats.StreamRecords))
	m.Add("turn_ledger_write_bytes", "total", int(stats.BytesWritten))
	m.Add("turn_ledger_replay_events", "total", int(stats.ReplayEvents))
	m.Add("turn_ledger_replay_bytes", "total", int(stats.ReplayBytes))
	m.Add("turn_ledger_replay_reset", "total", int(stats.ReplayResets))
	m.Add("turn_ledger_compaction", "success", int(stats.Compactions))
	m.Add("turn_ledger_compaction", "failed", int(stats.CompactionFailures))
	m.Add("turn_ledger_compaction_bytes", "before", int(stats.BytesBeforeCompact))
	m.Add("turn_ledger_compaction_bytes", "after", int(stats.BytesAfterCompact))
	m.Add("turn_ledger_failure", "write", int(stats.WriteFailures))
	m.Add("turn_ledger_recovery", "torn_tail", int(stats.TornTails))
	m.Add("turn_ledger_projection_retry", "total", int(stats.ProjectionRetries))
	latencyBuckets := []string{"lt_1ms", "1_5ms", "5_20ms", "20_100ms", "gte_100ms"}
	for i, bucket := range latencyBuckets {
		m.Add("turn_ledger_append_latency", bucket, int(stats.AppendLatencyBuckets[i]))
		m.Add("turn_ledger_replay_latency", bucket, int(stats.ReplayLatencyBuckets[i]))
		m.Add("turn_ledger_compact_latency", bucket, int(stats.CompactLatencyBuckets[i]))
	}
	switch {
	case stats.FileSizeBytes < 256<<10:
		m.Inc("turn_ledger_file_size", "lt_256k")
	case stats.FileSizeBytes < 1<<20:
		m.Inc("turn_ledger_file_size", "256k_1m")
	case stats.FileSizeBytes < 8<<20:
		m.Inc("turn_ledger_file_size", "1m_8m")
	case stats.FileSizeBytes < 32<<20:
		m.Inc("turn_ledger_file_size", "8m_32m")
	default:
		m.Inc("turn_ledger_file_size", "gte_32m")
	}
	if stats.UnconfirmedTurns > 0 {
		m.Add("turn_ledger_projection_pending", "total", stats.UnconfirmedTurns)
	}
}

func ObserveControllerTurnEventMetrics(m *Aggregator, ctrl any) {
	if m == nil || ctrl == nil {
		return
	}
	if drainer, ok := ctrl.(interface {
		DrainTurnEventMetrics() turnevent.MetricsSnapshot
	}); ok {
		m.observeTurnEventMetrics(drainer.DrainTurnEventMetrics())
	}
}

// Persist merges the session delta into the pending file and resets it, so a
// force-kill loses at most the counts since the last turn.
func (m *Aggregator) Persist() {
	m.mu.Lock()
	if len(m.c) == 0 {
		m.mu.Unlock()
		return
	}
	delta := m.c
	m.c = Counters{}
	m.mu.Unlock()

	PendingMu.Lock()
	pending := ReadCounters(m.Path)
	pending.Merge(delta)
	WriteCounters(m.Path, pending)
	PendingMu.Unlock()
}

func ReadCounters(path string) Counters {
	b, err := tabcore.ReadFileUTF8(path)
	if err != nil {
		return Counters{}
	}
	var c Counters
	if json.Unmarshal(b, &c) != nil || c == nil {
		return Counters{}
	}
	return c
}

func WriteCounters(path string, c Counters) {
	if b, err := json.Marshal(c); err == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
}

type Counter struct {
	Signal string `json:"signal"`
	Bucket string `json:"bucket"`
	Count  int    `json:"count"`
}

type Payload struct {
	InstallID      string    `json:"installId,omitempty"`
	Version        string    `json:"version"`
	OS             string    `json:"os"`
	Arch           string    `json:"arch,omitempty"`
	Channel        string    `json:"channel,omitempty"`
	OSBuild        int       `json:"osBuild,omitempty"`
	OSRevision     int       `json:"osRevision,omitempty"`
	DistroID       string    `json:"distroId,omitempty"`
	DistroVersion  string    `json:"distroVersion,omitempty"`
	KernelVersion  string    `json:"kernelVersion,omitempty"`
	SessionType    string    `json:"sessionType,omitempty"`
	RuntimeEngine  string    `json:"runtimeEngine,omitempty"`
	RuntimeVersion string    `json:"runtimeVersion,omitempty"`
	GPUMode        string    `json:"gpuMode,omitempty"`
	Counters       []Counter `json:"counters"`
}

func Flatten(c Counters) []Counter {
	out := make([]Counter, 0, len(c))
	for sig, buckets := range c {
		for b, n := range buckets {
			if n > 0 {
				out = append(out, Counter{Signal: sig, Bucket: b, Count: n})
			}
		}
	}
	return out
}
