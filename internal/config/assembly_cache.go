package config

// tl1860 方案B：config 段三层缓存（20261205 用户拍板「按新设计来」）。
//
//   L1 公共段（进程内存，每 user-config 版本一次）：Default() + user config
//      合并 + user 级迁移 + 快照非凭据部分——所有项目/tab 共享。
//   L2 拼装段（每项目，毫秒级）：project reasonix.toml 合并 + .env 展开 +
//      键覆盖 + 凭据现场解析——95.7% 项目无 project toml ≈0 成本。
//   L3 磁盘缓存（跨启动）：L1 结果持久化；键 = sha256(user config 内容 +
//      构建标识 + Default 结构版本)。配置改/升级 → 键变 → 自动重算。
//
// 硬边界（tl1860）：resolvedAPIKey 等凭据绝不落盘——模板/磁盘快照只含
// 未解析的配置面（ProviderEntry.resolvedAPIKey 为非导出字段，JSON 跳过；
// 凭据每次启动由 L2 从 .env/keyring 现场解析）。不改权威 JSONL/sidecar/CAS。
//
// 池生命周期：generation 计数 + 失效广播（InvalidateUserConfigAssemblyCache），
// 池按 key 多代共存（替代 last-writer-wins 单槽），FIFO 限深。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
)

// userAssemblyDefaultStructureVersion must be bumped whenever Default()
// output changes shape or semantics in a way that should invalidate an
// on-disk L1 snapshot (new/retired fields, changed default values).
const userAssemblyDefaultStructureVersion = 1

// userAssemblyDiskFormatVersion guards the on-disk encoding itself.
const userAssemblyDiskFormatVersion = 1

// userAssemblyPoolDepth bounds the in-process pool: the current generation
// plus a few recent ones (settings saves create a new generation per save).
const userAssemblyPoolDepth = 4

// BootAssemblyMigrations carries the boot migration/upgrade outcomes the
// boot notice emitter used to read from individual call results. User-side
// results are cached with L1 (they only depend on the user config content);
// project-side results are recomputed per root, per boot.
type BootAssemblyMigrations struct {
	LegacyResult *MigrationResult
	LegacyErr    error

	UserUpgradesChanged bool
	UserUpgradesErr     error

	StepLimitsChanged bool
	StepLimitsErr     error
	RedactChanged     bool
	RedactErr         error
	MemoryCompilerChanged bool
	MemoryCompilerErr     error
	MultiThresholdChanged bool
	MultiThresholdErr     error
}

// BootAssemblyInfo reports how the boot config snapshot was assembled.
// Observation only: consumers must not branch product behavior on hit/miss.
type BootAssemblyInfo struct {
	Migrations BootAssemblyMigrations
	L1Hit      bool   // served from the in-process pool
	L3Hit      bool   // in-process miss, served from the disk snapshot
	KeyPrefix  string // first 8 hex chars of the assembly cache key
	BuildMS    int64
	L2MS       int64
	CredsMS    int64
	TotalMS    int64
}

// userAssemblyEntry is one L1 generation. templateJSON is the JSON form of
// the assembled user-level template (exported Config state + explicit side
// fields); every consumer unmarshals a private copy so no two tabs share
// mutable state. Credentials are absent by construction.
type userAssemblyEntry struct {
	key       string
	createdAt time.Time

	templateJSON             []byte
	systemPromptFileSource   promptFileSource
	providerSources          map[string]providerSourceScope
	loadWarnings             []string
	userPluginsJSON          []byte
	userProvidersJSON        []byte
	userProviderAccess       []string
	userProviderAccessOK     bool
	userDefaultModel         string
	userDefaultModelExplicit bool
	migrations               BootAssemblyMigrations
}

// userAssemblyPool is the L1 in-process pool. Entries are keyed by content
// hash so concurrent tab builds for the same user config share one assembly;
// settings edits produce a new key and a new generation.
var userAssemblyPool = struct {
	mu         sync.Mutex
	generation uint64
	entries    map[string]*userAssemblyEntry
}{entries: map[string]*userAssemblyEntry{}}

// UserConfigAssemblyGeneration returns the current assembly generation.
// It increments on every L1 insert and every invalidation broadcast.
func UserConfigAssemblyGeneration() uint64 {
	userAssemblyPool.mu.Lock()
	defer userAssemblyPool.mu.Unlock()
	return userAssemblyPool.generation
}

// InvalidateUserConfigAssemblyCache broadcasts an invalidation: every cached
// L1 generation is dropped and the generation counter advances. Correctness
// never depends on this call (keys are content hashes); it exists so saves
// release template memory promptly. It must NOT clear the disk cache — the
// next boot validates content by key.
func InvalidateUserConfigAssemblyCache() {
	userAssemblyPool.mu.Lock()
	defer userAssemblyPool.mu.Unlock()
	userAssemblyPool.entries = map[string]*userAssemblyEntry{}
	userAssemblyPool.generation++
}

func userAssemblyPoolInsert(entry *userAssemblyEntry) {
	userAssemblyPool.mu.Lock()
	defer userAssemblyPool.mu.Unlock()
	userAssemblyPool.entries[entry.key] = entry
	userAssemblyPool.generation++
	for len(userAssemblyPool.entries) > userAssemblyPoolDepth {
		oldestKey := ""
		var oldest time.Time
		for k, e := range userAssemblyPool.entries {
			if oldestKey == "" || e.createdAt.Before(oldest) {
				oldestKey, oldest = k, e.createdAt
			}
		}
		delete(userAssemblyPool.entries, oldestKey)
	}
}

func userAssemblyPoolLookup(key string) *userAssemblyEntry {
	userAssemblyPool.mu.Lock()
	defer userAssemblyPool.mu.Unlock()
	entry, ok := userAssemblyPool.entries[key]
	if !ok {
		return nil
	}
	return entry
}

// userAssemblyBuildIdentity distinguishes binaries for the cache key. The
// VCS revision changes on every release commit; dev builds fall back to a
// stable placeholder (defaultStructureVersion still guards semantic drift).
var userAssemblyBuildIdentity = sync.OnceValue(func() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && setting.Value != "" {
				return setting.Value
			}
		}
	}
	return "dev"
})

// userAssemblyCacheKey = sha256(home | user config path | raw user config
// bytes | build identity | Default structure version | disk format version).
// The home directory participates because L1 semantics depend on home-scoped
// state (legacy migration markers, LKG snapshot location).
func userAssemblyCacheKey() (string, string, error) {
	userPath := userConfigLoadPath()
	var content []byte
	if userPath != "" {
		resolved, exists, err := statConfigPath(userPath)
		if err != nil {
			return "", "", fmt.Errorf("config assembly: stat user config: %w", err)
		}
		if exists {
			content, err = os.ReadFile(resolved)
			if err != nil {
				return "", "", fmt.Errorf("config assembly: read user config: %w", err)
			}
		}
	}
	digest := sha256.New()
	digest.Write([]byte(ReasonixHomeDir()))
	digest.Write([]byte{0})
	digest.Write([]byte(userPath))
	digest.Write([]byte{0})
	digest.Write(content)
	digest.Write([]byte{0})
	digest.Write([]byte(userAssemblyBuildIdentity()))
	digest.Write([]byte{0})
	fmt.Fprintf(digest, "%d/%d", userAssemblyDefaultStructureVersion, userAssemblyDiskFormatVersion)
	key := hex.EncodeToString(digest.Sum(nil))
	return key, key[:8], nil
}

// userAssemblyDiskPath is the single-slot L3 location. One user config per
// home means one live key; older key files are pruned on the next save.
func userAssemblyDiskPath() string {
	home := ReasonixHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, "cache", "config-assembly")
}

type userAssemblyDisk struct {
	FormatVersion            int
	BuildIdentity            string
	Key                      string
	Template                 json.RawMessage
	SystemPromptFileSource   promptFileSource
	ProviderSources          map[string]providerSourceScope
	LoadWarnings             []string
	UserPlugins              json.RawMessage
	UserProviders            json.RawMessage
	UserProviderAccess       []string
	UserProviderAccessOK     bool
	UserDefaultModel         string
	UserDefaultModelExplicit bool
}

func userAssemblyDiskLoad(key string) *userAssemblyDisk {
	dir := userAssemblyDiskPath()
	if dir == "" || key == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(dir, key+".json"))
	if err != nil {
		return nil
	}
	var disk userAssemblyDisk
	if err := json.Unmarshal(data, &disk); err != nil {
		return nil
	}
	if disk.FormatVersion != userAssemblyDiskFormatVersion ||
		disk.BuildIdentity != userAssemblyBuildIdentity() ||
		disk.Key != key ||
		len(disk.Template) == 0 {
		return nil
	}
	return &disk
}

// userAssemblyDiskSave persists one L1 generation. Best-effort: failures are
// logged and never block boot. Older key files are pruned to keep the slot
// single. Credentials cannot leak here: template/userPlugins/userProviders
// are JSON encodings whose unexported credential fields are skipped.
func userAssemblyDiskSave(key string, entry *userAssemblyEntry) {
	dir := userAssemblyDiskPath()
	if dir == "" || key == "" || entry == nil {
		return
	}
	disk := userAssemblyDisk{
		FormatVersion:            userAssemblyDiskFormatVersion,
		BuildIdentity:            userAssemblyBuildIdentity(),
		Key:                      key,
		Template:                 json.RawMessage(entry.templateJSON),
		SystemPromptFileSource:   entry.systemPromptFileSource,
		ProviderSources:          entry.providerSources,
		LoadWarnings:             entry.loadWarnings,
		UserPlugins:              json.RawMessage(entry.userPluginsJSON),
		UserProviders:            json.RawMessage(entry.userProvidersJSON),
		UserProviderAccess:       entry.userProviderAccess,
		UserProviderAccessOK:     entry.userProviderAccessOK,
		UserDefaultModel:         entry.userDefaultModel,
		UserDefaultModelExplicit: entry.userDefaultModelExplicit,
	}
	data, err := json.Marshal(&disk)
	if err != nil {
		slog.Warn("config: assembly disk cache encode failed", "err", err)
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Warn("config: assembly disk cache mkdir failed", "dir", dir, "err", err)
		return
	}
	if err := fileutil.AtomicWriteFile(filepath.Join(dir, key+".json"), data, 0o600); err != nil {
		slog.Warn("config: assembly disk cache write failed", "err", err)
		return
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, item := range entries {
			if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") || item.Name() == key+".json" {
				continue
			}
			_ = os.Remove(filepath.Join(dir, item.Name()))
		}
	}
}

// configJSONDecode unmarshals a Config-side payload preserving integer
// fidelity in map[string]any trees (ExtraBody): standard decoding would
// turn TOML integers into float64, so numbers are kept as json.Number and
// normalized back to int64/float64 afterwards.
func configJSONDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if cfg, ok := v.(*Config); ok && cfg != nil {
		normalizeExtraBodyNumbers(cfg)
	}
	return nil
}

func configJSONEncode(v any) ([]byte, error) {
	return json.Marshal(v)
}

// providerEntriesJSONDecode decodes cached provider entries with the same
// number fidelity as configJSONDecode (plain Unmarshal would turn ExtraBody
// integers into float64).
func providerEntriesJSONDecode(data []byte) ([]ProviderEntry, error) {
	entries := []ProviderEntry{}
	if len(data) == 0 {
		return entries, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&entries); err != nil {
		return nil, err
	}
	for i := range entries {
		if len(entries[i].ExtraBody) > 0 {
			entries[i].ExtraBody = normalizeNumberTree(entries[i].ExtraBody).(map[string]any)
		}
	}
	return entries, nil
}

// normalizeExtraBodyNumbers converts json.Number leaves inside every
// provider ExtraBody back to int64 (exact via the literal) or float64, so a
// cached round-trip is indistinguishable from a fresh TOML decode.
func normalizeExtraBodyNumbers(cfg *Config) {
	if cfg == nil {
		return
	}
	for i := range cfg.Providers {
		if len(cfg.Providers[i].ExtraBody) > 0 {
			cfg.Providers[i].ExtraBody = normalizeNumberTree(cfg.Providers[i].ExtraBody).(map[string]any)
		}
	}
}

func cloneProviderSourceScopeMap(in map[string]providerSourceScope) map[string]providerSourceScope {
	if in == nil {
		return nil
	}
	out := make(map[string]providerSourceScope, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func normalizeNumberTree(v any) any {
	switch node := v.(type) {
	case json.Number:
		if n, err := strconv.ParseInt(node.String(), 10, 64); err == nil {
			return n
		}
		if f, err := node.Float64(); err == nil {
			return f
		}
		return node.String()
	case map[string]any:
		for k, item := range node {
			node[k] = normalizeNumberTree(item)
		}
		return node
	case []any:
		for i, item := range node {
			node[i] = normalizeNumberTree(item)
		}
		return node
	default:
		return v
	}
}

// tl2390BuildHook is a deterministic test seam placed exactly in the save
// interleave window: after the build consumed every template byte and before
// the re-key read. Always nil in production (one nil comparison, zero cost);
// tests run a real save through writeConfigFileResolved at that fixed point
// instead of guessing with sleeps. The window semantics are independent of
// goroutine scheduling — a cross-process save lands in the same interval.
var tl2390BuildHook func()

// LoadBootRuntimeSnapshotForRoot is the tl1860 boot config path: it returns
// the same observable result as LoadModelRuntimeSnapshot (load + freeze +
// edit-lock contract) assembled through the three-layer cache, plus the
// migration report boot needs for its notices. The snapshot locks cover the
// assemble+credentials+freeze section exactly like LoadModelRuntimeSnapshot;
// migrations run OUTSIDE them (same as boot.go:407-413's historical order —
// the migration helpers take LockConfigFileEdits, which shares the userEditMu
// process mutex with LockUserConfigEdits, so holding the outer lock across a
// migration would self-deadlock).
func LoadBootRuntimeSnapshotForRoot(root string) (*Config, BootAssemblyInfo, error) {
	started := time.Now()
	info := BootAssemblyInfo{}

	key, keyPrefix, err := userAssemblyCacheKey()
	if err != nil {
		return nil, info, err
	}
	info.KeyPrefix = keyPrefix

	entry := userAssemblyPoolLookup(key)
	if entry != nil {
		info.L1Hit = true
	} else if disk := userAssemblyDiskLoad(key); disk != nil {
		if entry = userAssemblyEntryFromDisk(disk); entry != nil {
			info.L3Hit = true
			entry.createdAt = time.Now()
			userAssemblyPoolInsert(entry)
		}
	}

	// 锁序契约（与旧 boot 完全同形）：迁移与项目级退役键迁移在快照锁外跑
	// （它们自带文件锁；boot.go:407-413 旧顺序就是锁外）。锁内只做拼装+
	// 凭据解析+冻结——迁移函数取 LockConfigFileEdits→userEditMu，与本
	// loader 的 LockUserConfigEdits 同一把进程互斥锁，锁内重入即死锁。
	buildStart := time.Now()
	if entry == nil {
		entry, err = userAssemblyBuild(root, key)
		if err != nil {
			return nil, info, err
		}
		// tl2390 测试同步缝:窗口=模板字节消费完成→再次取键之前。
		if tl2390BuildHook != nil {
			tl2390BuildHook()
		}
		// User-side migrations may have rewritten the config file after the
		// key's bytes were read. Re-hash and file the entry under the key the
		// NEXT boot will compute, so the upgraded config is cached on first
		// build instead of rebuilding once more.
		if newKey, newPrefix, keyErr := userAssemblyCacheKey(); keyErr == nil && newKey != key {
			entry.key = newKey
			info.KeyPrefix = newPrefix
		}
		// Migration errors must not be cached: the next boot has to retry
		// (matching today's per-boot behavior for failed migrations).
		if !assemblyMigrationsFailed(&entry.migrations) {
			userAssemblyPoolInsert(entry)
			userAssemblyDiskSave(entry.key, entry)
		}
	}
	info.BuildMS = time.Since(buildStart).Milliseconds()

	// 项目级退役键迁移：每 root 每 boot 一次（锁外），结果并入迁移报告。
	projectMig := migrateProjectRetiredKeysForRoot(root)
	info.Migrations = combineAssemblyMigrations(&entry.migrations, &projectMig)
	// 一次性迁移标志投递后即清零：entry 会被同进程后续 boot（其他 root）
	// 复用，不清零会重复发「User configuration was upgraded」类通知。
	// L3 快照不持久化迁移报告，跨进程天然只投递一次。
	entry.migrations = BootAssemblyMigrations{}

	// --- 锁内装配段：LoadModelRuntimeSnapshot 同一契约 ---
	unlock := LockUserConfigEdits()
	defer unlock()
	unlockCredentials, err := LockUserCredentialEdits()
	if err != nil {
		return nil, info, err
	}
	defer unlockCredentials()
	if err := currentUserConfigEditLockError(); err != nil {
		return nil, info, err
	}

	l2Start := time.Now()
	cfg, err := userAssemblyApplyForRoot(entry, root)
	info.L2MS = time.Since(l2Start).Milliseconds()
	if err != nil {
		return nil, info, err
	}
	credsStart := time.Now()
	// Credential store pinning: identical effect to loadCredentialStoreForRoot,
	// with the env-name set derived from the assembled config (the merged
	// provider list at this point is the same set the file-based derivation
	// recomputes) — no second full parse per boot.
	loadCredentialStoreForConfigNames(credentialEnvNamesFromConfig(cfg))
	resolveProviderCredentialsForRoot(root, cfg)
	cfg.FreezeProviderCredentials()
	info.CredsMS = time.Since(credsStart).Milliseconds()

	info.TotalMS = time.Since(started).Milliseconds()
	slog.Info("config: boot assembly",
		"root", root,
		"key", info.KeyPrefix,
		"l1_hit", info.L1Hit,
		"l3_hit", info.L3Hit,
		"build_ms", info.BuildMS,
		"l2_ms", info.L2MS,
		"creds_ms", info.CredsMS,
		"total_ms", info.TotalMS,
	)
	return cfg, info, nil
}

// migrateProjectRetiredKeysForRoot strips retired keys from THIS root's
// project reasonix.toml (unlocked — the strip helpers take their own file
// locks). Files without retired keys are untouched; absent files are skipped.
func migrateProjectRetiredKeysForRoot(root string) BootAssemblyMigrations {
	var mig BootAssemblyMigrations
	root = resolveRoot(root)
	projectPath := "reasonix.toml"
	if root != "." {
		projectPath = filepath.Join(root, "reasonix.toml")
	}
	resolved, exists, err := statConfigPath(projectPath)
	if err != nil || !exists {
		return mig
	}
	for _, item := range []struct {
		strip func(string) (string, bool)
		set   func(changed bool, err error)
	}{
		{stripLegacyAgentStepLimitLines, func(changed bool, err error) { mig.StepLimitsChanged, mig.StepLimitsErr = changed, err }},
		{stripLegacyRedactToolOutputLines, func(changed bool, err error) { mig.RedactChanged, mig.RedactErr = changed, err }},
		{stripLegacyMemoryCompilerLines, func(changed bool, err error) { mig.MemoryCompilerChanged, mig.MemoryCompilerErr = changed, err }},
		{stripLegacyMultiThresholdCompactionLines, func(changed bool, err error) { mig.MultiThresholdChanged, mig.MultiThresholdErr = changed, err }},
	} {
		changed, err := migrateRetiredConfigKeysFile(resolved, item.strip)
		item.set(changed, err)
	}
	if err := migrateLegacyMCPTiersFile(resolved); err != nil {
		slog.Warn("config: legacy mcp tier migration failed", "path", resolved, "err", err)
	}
	return mig
}

// combineAssemblyMigrations merges cached user-side results with this boot's
// project-side results. Cached entries never carry errors (error builds are
// not cached), so a fresh project error surfaces as-is.
func combineAssemblyMigrations(cached, project *BootAssemblyMigrations) BootAssemblyMigrations {
	merged := *cached
	merged.StepLimitsChanged = cached.StepLimitsChanged || project.StepLimitsChanged
	merged.StepLimitsErr = firstNonNilError(cached.StepLimitsErr, project.StepLimitsErr)
	merged.RedactChanged = cached.RedactChanged || project.RedactChanged
	merged.RedactErr = firstNonNilError(cached.RedactErr, project.RedactErr)
	merged.MemoryCompilerChanged = cached.MemoryCompilerChanged || project.MemoryCompilerChanged
	merged.MemoryCompilerErr = firstNonNilError(cached.MemoryCompilerErr, project.MemoryCompilerErr)
	merged.MultiThresholdChanged = cached.MultiThresholdChanged || project.MultiThresholdChanged
	merged.MultiThresholdErr = firstNonNilError(cached.MultiThresholdErr, project.MultiThresholdErr)
	return merged
}

func firstNonNilError(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func assemblyMigrationsFailed(m *BootAssemblyMigrations) bool {
	return m.LegacyErr != nil || m.UserUpgradesErr != nil ||
		m.StepLimitsErr != nil || m.RedactErr != nil ||
		m.MemoryCompilerErr != nil || m.MultiThresholdErr != nil
}

func userAssemblyEntryFromDisk(disk *userAssemblyDisk) *userAssemblyEntry {
	entry := &userAssemblyEntry{
		key:                      disk.Key,
		createdAt:                time.Now(),
		templateJSON:             append([]byte(nil), disk.Template...),
		systemPromptFileSource:   disk.SystemPromptFileSource,
		providerSources:          cloneProviderSourceScopeMap(disk.ProviderSources),
		loadWarnings:             slices.Clone(disk.LoadWarnings),
		userPluginsJSON:          append([]byte(nil), disk.UserPlugins...),
		userProvidersJSON:        append([]byte(nil), disk.UserProviders...),
		userProviderAccess:       slices.Clone(disk.UserProviderAccess),
		userProviderAccessOK:     disk.UserProviderAccessOK,
		userDefaultModel:         disk.UserDefaultModel,
		userDefaultModelExplicit: disk.UserDefaultModelExplicit,
	}
	return entry
}

// userAssemblyBuild assembles the L1 template for one key: boot's user-side
// migrations (they may rewrite the user config — run before the key's bytes
// were hashed, matching boot's historical order) followed by the user half
// of loadForRoot. The template is pre-normalize and credential-free;
// normalize runs per root after the project merge, exactly as loadForRoot
// runs it on the merged config.
func userAssemblyBuild(root string, key string) (*userAssemblyEntry, error) {
	entry := &userAssemblyEntry{key: key, createdAt: time.Now()}
	mig := &entry.migrations

	// --- boot's user-side migrations (boot.go:407-413 order preserved) ---
	mig.LegacyResult, mig.LegacyErr = MigrateLegacyIfNeededForRoot(root)
	mig.UserUpgradesChanged, mig.UserUpgradesErr = ApplyUserConfigUpgradesOnStartup(UserConfigPath())
	userPath := userConfigLoadPath()
	if userPath != "" {
		if _, exists, err := statConfigPath(userPath); err != nil {
			return nil, err
		} else if exists {
			strips := []struct {
				strip func(string) (string, bool)
				set   func(changed bool, err error)
			}{
				{stripLegacyAgentStepLimitLines, func(changed bool, err error) { mig.StepLimitsChanged, mig.StepLimitsErr = changed, err }},
				{stripLegacyRedactToolOutputLines, func(changed bool, err error) { mig.RedactChanged, mig.RedactErr = changed, err }},
				{stripLegacyMemoryCompilerLines, func(changed bool, err error) { mig.MemoryCompilerChanged, mig.MemoryCompilerErr = changed, err }},
				{stripLegacyMultiThresholdCompactionLines, func(changed bool, err error) { mig.MultiThresholdChanged, mig.MultiThresholdErr = changed, err }},
			}
			// A failed strip is reported through the migration report (boot
			// emits per-migration notices) and disables caching for this
			// build — the next boot retries, matching per-boot behavior.
			for _, item := range strips {
				changed, err := migrateRetiredConfigKeysFile(userPath, item.strip)
				item.set(changed, err)
			}
			if err := migrateLegacyMCPTiersFile(userPath); err != nil {
				slog.Warn("config: legacy mcp tier migration failed", "path", userPath, "err", err)
			}
		}
	}

	// --- template: Default + user merge (loadForRoot user half) ---
	cfg := Default()
	// Environment override only: with no env, keep Default's CredentialsStore
	// (the merged file value wins later, exactly like credentialsStoreMode).
	if envMode := credentialsStoreModeFromEnv(); envMode != "" {
		cfg.CredentialsStore = envMode
	}
	var expansionEnv map[string]string // project .env is L2; template carries none
	cfg.setExpansionEnv(expansionEnv)

	var tomlSources []string
	userDefaultModelExplicit := false
	if uc := userConfigLoadPath(); uc != "" {
		if _, err := resolveConfigAccessPath(uc, true); err != nil {
			return nil, err
		}
		tomlSources = append(tomlSources, uc)
		meta, err := mergeFileSnapshot(cfg, uc)
		if err != nil {
			// Never rewrite the broken original file. Prefer the last verified
			// snapshot in memory, then built-in defaults (load.go LKG contract).
			lkgCfg := Default()
			lkgCfg.setExpansionEnv(expansionEnv)
			if envMode := credentialsStoreModeFromEnv(); envMode != "" {
				lkgCfg.CredentialsStore = envMode
			}
			if lkgErr := loadLastKnownGoodUserConfig(lkgCfg); lkgErr == nil {
				*cfg = *lkgCfg
				cfg.addLoadWarning(fmt.Sprintf(
					"user config %s is invalid (%v); using last-known-good snapshot in memory without modifying the original file",
					uc, err,
				))
			} else {
				cfg.addLoadWarning(fmt.Sprintf(
					"user config %s is invalid (%v); using built-in defaults in memory without modifying the original file",
					uc, err,
				))
			}
		} else {
			userDefaultModelExplicit = meta.IsDefined("default_model")
			if meta.IsDefined("agent", "system_prompt_file") {
				cfg.systemPromptFileSource = promptFileSourceUser
			}
		}
	}
	if cfg.systemPromptFileSource == promptFileSourceUnknown && cfg.Agent.SystemPromptFile != "" {
		cfg.systemPromptFileSource = promptFileSourceUser
	}

	// User-source entry merges — the parse results L2 reuses (later-wins
	// rules live in the shared merge cores; project entries join at L2).
	pluginSources := tomlSources
	plugins, err := mergeTOMLPlugins(pluginSources)
	if err != nil {
		cfg.addLoadWarning(fmt.Sprintf("plugin configuration could not be merged (%v); continuing without those entries", err))
		plugins = nil
	}
	if pluginsJSON, encErr := configJSONEncode(plugins); encErr == nil {
		entry.userPluginsJSON = pluginsJSON
	}
	providers, providerSources, _, sawProviders, provErr := mergeTOMLProviders(tomlSources)
	if provErr != nil {
		cfg.addLoadWarning(fmt.Sprintf("provider configuration could not be merged (%v); keeping providers already loaded", provErr))
		providers, providerSources, sawProviders = nil, nil, false
	}
	if providersJSON, encErr := configJSONEncode(providers); encErr == nil {
		entry.userProvidersJSON = providersJSON
	}
	entry.providerSources = providerSources
	access, accessOK, accessErr := mergeTOMLProviderAccess(tomlSources)
	if accessErr != nil {
		cfg.addLoadWarning(fmt.Sprintf("provider access configuration could not be merged (%v)", accessErr))
		access, accessOK = nil, false
	}
	entry.userProviderAccess = access
	entry.userProviderAccessOK = accessOK
	if sawProviders {
		cfg.Providers = providers
	}
	if plugins != nil {
		cfg.Plugins = plugins
	}
	entry.userDefaultModel = cfg.DefaultModel
	entry.userDefaultModelExplicit = userDefaultModelExplicit

	templateJSON, err := configJSONEncode(cfg)
	if err != nil {
		return nil, fmt.Errorf("config assembly: encode template: %w", err)
	}
	entry.templateJSON = templateJSON
	entry.systemPromptFileSource = cfg.systemPromptFileSource
	entry.loadWarnings = cfg.loadWarnings
	return entry, nil
}

// userAssemblyApplyForRoot is the L2 assembly: a private copy of the L1
// template plus this root's project layer, reproducing loadForRoot's exact
// merge/restore/normalize order.
func userAssemblyApplyForRoot(entry *userAssemblyEntry, root string) (*Config, error) {
	root = resolveRoot(root)

	cfg := &Config{}
	if err := configJSONDecode(entry.templateJSON, cfg); err != nil {
		return nil, fmt.Errorf("config assembly: decode template: %w", err)
	}
	cfg.systemPromptFileSource = entry.systemPromptFileSource
	cfg.loadWarnings = slices.Clone(entry.loadWarnings)

	projectTOML := "reasonix.toml"
	if root != "." {
		projectTOML = filepath.Join(root, "reasonix.toml")
	}
	_, projectExists, err := statConfigPath(projectTOML)
	if err != nil {
		projectExists = false
	}
	projectValid := false
	if projectExists {
		if _, err := resolveConfigAccessPath(projectTOML, false); err != nil {
			return nil, err
		}
		// Project-side retired-key migrations run in the loader's unlocked
		// phase (migrateProjectRetiredKeysForRoot) so retired keys neither
		// decode nor warn here — and so the strip helpers' file locks never
		// nest inside this function's caller-held snapshot locks.
	}

	cfg.setExpansionEnv(loadProjectDotEnvForExpansion(root))

	if projectExists {
		meta, mergeErr := mergeFileSnapshot(cfg, projectTOML)
		if mergeErr != nil {
			// Project config damage is isolated to this workspace.
			cfg.addLoadWarning(fmt.Sprintf(
				"project config %s is invalid (%v); ignored for this workspace",
				projectTOML, mergeErr,
			))
		} else {
			projectValid = true
			if meta.IsDefined("agent", "system_prompt_file") {
				cfg.systemPromptFileSource = promptFileSourceProject
			}
		}
	}

	// A project reasonix.toml must not alter user-global choices. The restore
	// source is a second private decode of the same template bytes, so no
	// field restored into cfg aliases the shared template.
	if projectValid {
		restore := &Config{}
		if err := configJSONDecode(entry.templateJSON, restore); err != nil {
			return nil, fmt.Errorf("config assembly: decode restore source: %w", err)
		}
		cfg.CLI = restore.CLI
		cfg.Secrets = restore.Secrets
		cfg.Sentinel = restore.Sentinel
		cfg.Remote = restore.Remote.Clone()
		cfg.Desktop.Language = restore.Desktop.Language
		cfg.Desktop.Currency = restore.Desktop.Currency
		cfg.Billing.DisplayCurrency = restore.Billing.DisplayCurrency
		cfg.Telemetry, cfg.Agent.LegacyAnchorSafetyGate = restore.Telemetry, restore.Agent.LegacyAnchorSafetyGate
		cfg.Sandbox.AllowGlobal = append([]string(nil), restore.Sandbox.AllowGlobal...)
	}

	// Plugins/providers/provider-access: cached user-source entries plus the
	// project file's entries through the same merge cores loadForRoot uses.
	projectSourcePath := ""
	if projectValid {
		projectSourcePath = projectTOML
	}
	if plugins, err := userAssemblyMergePlugins(entry, projectSourcePath); err != nil {
		cfg.addLoadWarning(fmt.Sprintf("plugin configuration could not be merged (%v); continuing without those entries", err))
	} else {
		cfg.Plugins = plugins
	}
	sawProviders := false
	if providers, sources, shadowed, saw, err := userAssemblyMergeProviders(entry, projectSourcePath); err != nil {
		cfg.addLoadWarning(fmt.Sprintf("provider configuration could not be merged (%v); keeping providers already loaded", err))
	} else if saw {
		sawProviders = true
		cfg.Providers = providers
		cfg.providerSources = sources
		cfg.shadowedProjectProviders = shadowed
	}
	if access, ok, err := userAssemblyMergeProviderAccess(entry, projectSourcePath); err != nil {
		cfg.addLoadWarning(fmt.Sprintf("provider access configuration could not be merged (%v)", err))
	} else if ok {
		cfg.Desktop.ProviderAccess = access
	}

	// Lowest-priority legacy MCP merge (v0.x window, marker-gated) runs after
	// the TOML entry re-merges — exactly loadForRoot's order, so cached-user
	// merges cannot drop legacy entries.
	if !mcpGlobalMigrationComplete() {
		legacyEntries, legacyErr := loadLegacyMCP(legacyConfigPath())
		if legacyErr != nil {
			cfg.addLoadWarning(fmt.Sprintf("legacy %s is invalid (%v); MCP servers from that file are ignored", legacyConfigPath(), legacyErr))
		}
		cfg.mergeMCPJSON(legacyEntries)
	}

	// Claude Code's .mcp.json (project root) merges after TOML sources.
	mcpFile := mcpJSONFile
	if root != "." {
		mcpFile = filepath.Join(root, mcpJSONFile)
	}
	entries, err := loadMCPJSON(mcpFile)
	if err != nil {
		cfg.addLoadWarning(fmt.Sprintf("project .mcp.json is invalid (%v); MCP servers from that file are ignored", err))
	} else {
		cfg.mergeMCPJSON(entries)
	}

	for _, warning := range mergeInstalledPluginPackages(cfg, root) {
		cfg.addLoadWarning(warning)
	}
	// persistedOfficialCurrency is derived (per-provider, from its own
	// persisted pricing fields) and unexported, so a cached round-trip loses
	// it — re-derive before the normalizers that read it. Only file-defined
	// providers carry the marker in the legacy path; Default's built-ins stay
	// unmarked (mirror load.go's marker contract exactly).
	if sawProviders {
		markPersistedDeepSeekOfficialPricing(cfg)
	}
	if err := normalizeLoadedConfig(cfg); err != nil {
		return nil, err
	}
	if entry.userDefaultModelExplicit {
		restoreUnresolvableProjectDefaultModel(cfg, entry.userDefaultModel)
	}
	// Environment override wins over the file-derived value (same precedence
	// as credentialsStoreMode, without re-decoding the file).
	if envMode := credentialsStoreModeFromEnv(); envMode != "" {
		cfg.CredentialsStore = envMode
	}
	return cfg, nil
}

// userAssemblyMergePlugins merges cached user-source plugin entries with the
// project file's entries through the shared merge core (same rules as
// mergeTOMLPlugins; cached entries re-enter the core idempotently). Empty
// project path = user entries only.
func userAssemblyMergePlugins(entry *userAssemblyEntry, projectPath string) ([]PluginEntry, error) {
	userPlugins := []PluginEntry{}
	if len(entry.userPluginsJSON) > 0 {
		if err := json.Unmarshal(entry.userPluginsJSON, &userPlugins); err != nil {
			return nil, fmt.Errorf("cached plugin entries: %w", err)
		}
	}
	index := map[string]int{}
	merged := appendPluginEntries(nil, index, userPlugins, providerSourceUser)
	if projectPath == "" {
		return merged, nil
	}
	var projectFile Config
	if _, err := decodeTOMLFile(projectPath, &projectFile); err != nil {
		return nil, fmt.Errorf("config %s: %w", projectPath, err)
	}
	return appendPluginEntries(merged, index, projectFile.Plugins, providerSourceProject), nil
}

func userAssemblyMergeProviders(entry *userAssemblyEntry, projectPath string) ([]ProviderEntry, map[string]providerSourceScope, []ProviderEntry, bool, error) {
	userProviders, err := providerEntriesJSONDecode(entry.userProvidersJSON)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("cached provider entries: %w", err)
	}
	var shadowedProject []ProviderEntry
	sources := map[string]providerSourceScope{}
	index := map[string]int{}
	merged := appendProviderEntries(nil, index, sources, &shadowedProject, userProviders, providerSourceUser)
	saw := len(userProviders) > 0
	if projectPath == "" {
		return merged, sources, shadowedProject, saw, nil
	}
	var projectFile Config
	if _, err := decodeTOMLFile(projectPath, &projectFile); err != nil {
		return nil, nil, nil, false, fmt.Errorf("config %s: %w", projectPath, err)
	}
	markPersistedDeepSeekOfficialPricing(&projectFile)
	projectSaw := len(projectFile.Providers) > 0
	merged = appendProviderEntries(merged, index, sources, &shadowedProject, projectFile.Providers, providerSourceProject)
	return merged, sources, shadowedProject, saw || projectSaw, nil
}

func userAssemblyMergeProviderAccess(entry *userAssemblyEntry, projectPath string) ([]string, bool, error) {
	srcs := []providerAccessSource{{
		declared: entry.userProviderAccessOK,
		names:    entry.userProviderAccess,
		user:     true,
	}}
	if projectPath != "" {
		var projectFile Config
		meta, err := decodeTOMLFile(projectPath, &projectFile)
		if err != nil {
			return nil, false, fmt.Errorf("config %s: %w", projectPath, err)
		}
		srcs = append(srcs, providerAccessSource{
			declared: meta.IsDefined("desktop", "provider_access"),
			names:    projectFile.Desktop.ProviderAccess,
			user:     false,
		})
	}
	merged, saw := mergeProviderAccessSources(srcs)
	return merged, saw, nil
}
