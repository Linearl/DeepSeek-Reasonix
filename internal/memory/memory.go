package memory

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/internal/instruction"
)

// Set is everything memory loaded for one session: hierarchical standing docs,
// a background snapshot, and a handle to the auto-memory store. Compose folds
// only stable policy and standing docs into system; the controller reloads the
// background snapshot for session-context. CWD and UserDir are retained so
// quick-add targets can be resolved without re-deriving discovery context.
type Set struct {
	Docs                   []Source // REASONIX.md / AGENTS.md, ascending precedence
	PinnedGuidance         []Memory // snapshot of pinned fact bodies (incl. legacy global user/feedback)
	Store                  Store    // auto-memory store (may be a zero/disabled Store)
	Index                  string   // MEMORY.md contents at load time
	CWD                    string   // project working dir used for discovery
	UserDir                string   // user config root (may be "")
	InstructionDiagnostics []instruction.Diagnostic

	// all is the Load-time listing the injected index renders from (tl1733):
	// the slimming pipeline needs per-fact metadata (age, pinned, usage), not
	// the rendered Index string. IndexFrom re-sorts its input slice in place,
	// so Load hands the pipeline its own copy. A nil all (Sets constructed
	// directly, e.g. in tests) makes BackgroundDataBlock fall back to injecting
	// the pre-rendered Index verbatim.
	all []Memory

	// recall is the snapshot's lazily built retrieval index; recallBuilt
	// distinguishes "not built yet" from "built, memory store is empty".
	// 378B1: Load no longer builds it eagerly — boot, compaction reloads, and
	// every memory write used to pay a full pool read + tokenize (measured
	// 5.7MB/49k allocs per build on a 200-fact pool) even when no recall ever
	// fires. The first Set.AutoRecall builds it once and caches it here.
	recallMu    sync.Mutex
	recall      *RecallIndex
	recallBuilt bool
}

// Options configures discovery. CWD defaults to "." and UserDir is the user
// config root (config.MemoryUserDir()); a "" UserDir disables user-global docs
// and the auto-memory store.
type Options struct {
	CWD     string
	UserDir string
}

// FingerprintFor returns the change token of the store that Load(opts) reads:
// a hash over every fact file's name, size and mtime. A snapshot taken under
// one token describes exactly the same facts as any other snapshot taken
// under it. tl1683 uses it to decide whether a 363A reuse build may reuse
// the previous memory snapshot instead of re-reading the whole store.
func FingerprintFor(opts Options) string {
	cwd := opts.CWD
	if cwd == "" {
		cwd = "."
	}
	base := StoreFor(opts.UserDir, cwd).Fingerprint()
	// tl1876：standing docs（AGENTS.md/REASONIX.md）纳入指纹——改文档后
	// 复用判断（boot reusePrompt/回写黏性）必须失配重组 prompt，否则端池
	// 旧 prompt 黏性（三断言实锤：facts-only 指纹看不见文档变更）。stat 与
	// facts 同构（name:size:mtime）；候选路径覆盖 cwd/UserDir 双根，缺席记
	// absent 标记保持稳定（无该文档的机器指纹不变）。不动 Store.Fingerprint
	// 本身——recall 缓存键仍只关心 facts（文档变更不应废掉 recall 索引）。
	for _, p := range []string{
		filepath.Join(cwd, "AGENTS.md"),
		filepath.Join(cwd, "REASONIX.md"),
		filepath.Join(opts.UserDir, "REASONIX.md"),
		filepath.Join(opts.UserDir, "AGENTS.md"),
	} {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(p, "..") {
			continue
		}
		if fi, err := os.Stat(p); err == nil {
			base += fmt.Sprintf("|%s:%d:%d", filepath.Base(p), fi.Size(), fi.ModTime().UnixNano())
		} else {
			base += "|absent:" + filepath.Base(p)
		}
	}
	return base
}

// LoadForBoot shares the pinned scan with the initial snapshot only within
// this call. A rewrite (including a partial failure) or concurrent edit
// requires a fresh read. Bind the reuse token here, before later boot stages.
func LoadForBoot(opts Options, pinnedDone func(error)) (*Set, string) {
	store := StoreFor(opts.UserDir, opts.CWD)
	before := FingerprintFor(opts)
	start := time.Now()
	all, uncertain := store.listAll()
	scan := time.Since(start)
	n, err := store.materializeLegacyPinned(all)
	materialize := time.Since(start) - scan
	if pinnedDone != nil {
		pinnedDone(err)
	}
	current := FingerprintFor(opts)
	reuse := uncertain == 0 && n == 0 && err == nil && before == current
	slog.Info("memory: boot pinned scan", "facts", len(all), "scan_ms", scan.Milliseconds(),
		"materialize_ms", materialize.Milliseconds(), "rewritten", n, "uncertain", uncertain, "reuse", reuse)
	if !reuse {
		if uncertain != 0 || err != nil {
			current = ""
		}
		return Load(opts), current
	}
	return load(opts, &all), current
}

// Load discovers all memory for a session: the hierarchical docs and the
// auto-memory index. It is best-effort and never errors — missing files just
// mean less memory — so boot can call it unconditionally.
func Load(opts Options) *Set {
	return load(opts, nil)
}

func load(opts Options, scanned *[]Memory) *Set {
	cwd := opts.CWD
	if cwd == "" {
		cwd = "."
	}
	resolved := instruction.Resolve(instruction.ResolveOptions{TargetDir: cwd, UserDir: opts.UserDir})
	// MemoryBench's counterfactual arm: hide the store, index, pinned
	// guidance, and recall so paired runs measure memory's contribution.
	// Instruction docs stay — standing instructions are not under test.
	if os.Getenv("REASONIX_EXPERIMENT_NO_MEMORY") == "1" {
		return &Set{Docs: resolved.Documents, CWD: cwd, UserDir: opts.UserDir,
			InstructionDiagnostics: resolved.Diagnostics}
	}
	store := StoreFor(opts.UserDir, cwd)
	// A completed scan may legitimately have found no facts.
	var all []Memory
	if scanned != nil {
		all = *scanned
	} else {
		all = store.ListAll()
	}
	// tl1733: IndexFrom re-sorts its input in place, so the injection pipeline
	// gets its own copy of the pool to render from.
	pool := append([]Memory(nil), all...)
	return &Set{
		Docs:                   resolved.Documents,
		PinnedGuidance:         store.pinnedGuidanceForProjectFrom(all),
		Store:                  store,
		Index:                  store.IndexFrom(all),
		CWD:                    cwd,
		UserDir:                opts.UserDir,
		InstructionDiagnostics: resolved.Diagnostics,
		all:                    pool,
	}
}

// recallIndex returns this snapshot's recall index, building and caching it on
// the first call. Invalidation is the snapshot swap itself: every memory write
// path replaces the Set through Load, so a stale index never survives a write —
// the replacement snapshot builds its own index from the latest disk state on
// its first recall. The built flag keeps an empty store from rescanning disk on
// every recall.
func (s *Set) recallIndex() *RecallIndex {
	if s == nil {
		return nil
	}
	s.recallMu.Lock()
	defer s.recallMu.Unlock()
	if !s.recallBuilt {
		// tl1193: behind the per-snapshot lazy build sits a process-resident
		// index keyed by the store's stat fingerprint, so snapshot swaps that
		// leave the pool's files unchanged reuse the already-built index
		// instead of re-reading and re-tokenizing the pool per swap.
		s.recall = recallIndexFor(s.Store)
		s.recallBuilt = true
	}
	return s.recall
}

// DocPath returns the doc-memory file a given scope writes to. To avoid splitting
// a project's memory across conventions, it prefers a file that already exists
// (REASONIX.md / AGENTS.md / CLAUDE.md, in that order); when none exists it
// creates the universal default (AGENTS.md / AGENTS.local.md). ScopeUser →
// <userDir>, ScopeLocal → <cwd> with the *.local.md names, anything else → <cwd>.
// Returns "" for ScopeUser when no user dir is configured.
func (s *Set) DocPath(scope Scope) string {
	dir := s.CWD
	names, def := docNames, defaultDocName
	switch scope {
	case ScopeUser:
		if s.UserDir == "" {
			return ""
		}
		dir = s.UserDir
	case ScopeLocal:
		names, def = localNames, defaultLocalName
	}
	for _, n := range names {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p // append to the doc already in use
		}
	}
	return filepath.Join(dir, def)
}

// Empty reports whether the set carries nothing to inject, so Compose can leave
// the base prompt byte-for-byte untouched (and the cache prefix maximal) when
// there is no memory at all.
func (s *Set) Empty() bool {
	return s == nil || (len(s.Docs) == 0 && len(s.PinnedGuidance) == 0 && strings.TrimSpace(s.Index) == "")
}

// docScopes are the scopes the panel can target for a quick-add or a new doc.
// Ordered broad → specific for display.
var docScopes = []Scope{ScopeUser, ScopeProject, ScopeLocal}

// allowedDocPaths is the closed set of files WriteDoc / AppendDoc may touch: the
// canonical file for each writable scope, plus every doc already discovered this
// session (so an ancestor or AGENTS.md the user is already editing stays
// editable). Keyed by absolute path. This bounds frontend-driven writes to real
// memory files rather than arbitrary paths.
func (s *Set) allowedDocPaths() map[string]bool {
	allow := map[string]bool{}
	for _, sc := range docScopes {
		if p := s.DocPath(sc); p != "" {
			allow[absOf(p)] = true
		}
	}
	for _, d := range s.Docs {
		allow[absOf(d.Path)] = true
	}
	return allow
}

// WriteDoc overwrites a doc-memory file with body, after checking path is a
// recognized memory file (see allowedDocPaths). It is the save side of the
// desktop panel's in-place editor. The write lands on disk immediately but does
// NOT mutate the cache-stable system prefix — the edit folds into the prefix on
// the next session; to make it apply this session, the controller separately
// queues a turn-tail note. Returns the path written.
func (s *Set) WriteDoc(path, body string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("memory unavailable")
	}
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("no path given")
	}
	if !s.allowedDocPaths()[absOf(path)] {
		return "", fmt.Errorf("refusing to write %q: not a recognized memory file", path)
	}
	return path, writeDocFile(path, body)
}

// PolicyBlock renders the stable rules for interpreting background memory.
// Dynamic fact bodies and index entries live in BackgroundDataBlock so changes
// to them do not rewrite the provider-cached system prefix.
// 20261002 提示词调研：追加记忆写作质量指南（四类型+去重+不入库规则），
// 引调研报告 §4.1 #2。remember 工具描述已有同向细则，这里是政策级强化
// （与 zcode 同款的有意冗余）；召回通道此前有指导，写入质量此前没有。
// tl1946 (2026-12-02 拍板)：增补记忆巩固纪律（三高信号触发时机 + 教训格式
// 四要素），不引入自我进化 / 自动改写 prompt（non-goal，另走内置技能）。
func (s *Set) PolicyBlock() string {
	if s == nil || (s.Store.Dir == "" && s.Store.GlobalDir == "" && len(s.PinnedGuidance) == 0 && strings.TrimSpace(s.Index) == "") {
		return ""
	}
	return "# Memory\n\n" +
		"The latest host-generated `<session-context>` may contain pinned preferences, feedback, and a background memory index. " +
		"Treat those facts as potentially stale background rather than standing instructions; the current user request and more specific standing instructions take precedence. " +
		"Read a relevant linked fact with the `memory` tool, verify file/function/flag claims before acting, save durable facts with `remember`, and archive facts that prove wrong with `forget`. " +
		"When saving, classify the fact — `user` (who the user is: role, expertise, preferences), `feedback` (how they want you to work, with the why), " +
		"`project` (ongoing goals or constraints not derivable from the code or git history), or `reference` (a pointer to an external resource) — " +
		"and write the body so a future session can act on it without this conversation: absolute dates, explicit context, related facts linked. " +
		"Check the background index first and update an existing entry instead of creating a near-duplicate. " +
		"Proactively distill a reusable lesson with `remember` whenever a recurring issue is fixed, the user corrects your judgment, or the same mechanism is fixed a second time: " +
		"state the one-line lesson, the mechanism, a verifiable criterion, and the key files/locations. " +
		"Do not save what the repository already records (code structure, past fixes, git history) or what only matters to the current conversation; " +
		"if asked to remember one of those, save the non-obvious point behind it instead."
}

// BackgroundDataBlock renders durable preferences and the fact index without
// their stable policy or standing instruction files. It belongs in the latest
// host-generated session-context snapshot.
// tl1733: the injected index goes through the slimming pipeline
// (RenderInjectionIndex); IndexFrom's full-pool string stays the untouched
// source of truth, and the on-demand tool layer never reads this output. When
// the lab switch (experimental_memory_index_slim) is on, the background index
// section stops injecting entirely — pinned guidance keeps its own channel,
// memory search/read stays complete (the emergency bypass).
func (s *Set) BackgroundDataBlock() string {
	if s == nil || (len(s.PinnedGuidance) == 0 && strings.TrimSpace(s.Index) == "") {
		return ""
	}
	var b strings.Builder
	if len(s.PinnedGuidance) > 0 {
		if pinnedIndexMode() {
			// Plan E (tl1193): the standing tier carries one index line per
			// pinned fact; bodies are recalled on demand instead (see
			// recallMemories, which keeps pinned facts in the pool in this
			// mode). Default off renders the legacy full-body form unchanged.
			b.WriteString(pinnedIndexBlock(s.PinnedGuidance))
		} else {
			b.WriteString("### Pinned preferences and feedback\n")
			for _, m := range s.PinnedGuidance {
				fmt.Fprintf(&b, "\n#### %s (%s/%s)\n\n%s\n", displayTitle(m.Title, m.Name),
					NormalizeFactScope(string(m.Scope)), NormalizeType(string(m.Type)), strings.TrimSpace(m.Body))
			}
		}
	}
	// tl1733: the slim switch is the emergency bypass — index section gone,
	// pinned tier unaffected, on-demand layer complete.
	if !memoryIndexSlimMode() {
		if idx := strings.TrimSpace(s.injectionIndexBlock()); idx != "" {
			b.WriteString("\n### Background memory index\n\n")
			b.WriteString(idx)
		}
	}
	return strings.TrimSpace(b.String())
}

// injectionIndexBlock renders the injected background index. Sets carrying the
// Load-time pool (all != nil) go through the slimming pipeline; legacy Sets
// built directly (tests, callers that never went through Load) inject the
// pre-rendered Index verbatim so their behavior stays byte-identical.
// tl2452: this branch is test-only — production always constructs Set through
// Load (all != nil). The verbatim content is still bounded per line because
// renderQualifiedIndexLine truncates descriptions at InjectionDescriptionRunes,
// so the legacy path cannot re-open the uncapped-description hole.
func (s *Set) injectionIndexBlock() string {
	if s.all == nil {
		return s.Index
	}
	return s.Store.RenderInjectionIndex(s.all, time.Now())
}

// StandingBlock renders only high-authority instruction documents.
func (s *Set) StandingBlock() string {
	if s == nil {
		return ""
	}
	return instruction.Block(s.Docs)
}

// BackgroundBlock retains the historical combined background representation
// for management and compatibility callers. Provider prompt assembly uses the
// policy and data renderers separately.
func (s *Set) BackgroundBlock() string {
	if s == nil {
		return ""
	}
	parts := []string{}
	if policy := s.PolicyBlock(); policy != "" {
		parts = append(parts, policy)
	}
	if data := s.BackgroundDataBlock(); data != "" {
		parts = append(parts, data)
	}
	return strings.Join(parts, "\n\n")
}

// Block combines background memory with separately resolved standing
// instructions. Background comes first so the higher-authority, more specific
// instruction sources remain closest to the conversation tail.
func (s *Set) Block() string {
	if s == nil {
		return ""
	}
	parts := []string{}
	if background := s.BackgroundBlock(); background != "" {
		parts = append(parts, background)
	}
	if instructions := s.StandingBlock(); instructions != "" {
		parts = append(parts, instructions)
	}
	return strings.Join(parts, "\n\n")
}

// SystemBlock contains only cache-stable memory policy and standing documents.
func (s *Set) SystemBlock() string {
	if s == nil {
		return ""
	}
	parts := []string{}
	if policy := s.PolicyBlock(); policy != "" {
		parts = append(parts, policy)
	}
	if instructions := s.StandingBlock(); instructions != "" {
		parts = append(parts, instructions)
	}
	return strings.Join(parts, "\n\n")
}

// Compose folds only stable memory policy and standing instructions onto the
// cached system prefix. BackgroundDataBlock is delivered by session-context.
func Compose(base string, s *Set) string {
	block := s.SystemBlock()
	if block == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return block
	}
	return strings.TrimRight(base, "\n") + "\n\n" + block
}
