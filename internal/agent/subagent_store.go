package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/provider"
	"reasonix/internal/store"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/tool"
)

type SubagentStatus string

const (
	SubagentRunning     SubagentStatus = "running"
	SubagentCompleted   SubagentStatus = "completed"
	SubagentFailed      SubagentStatus = "failed"
	SubagentInterrupted SubagentStatus = "interrupted"
)

// SubagentMeta is the sidecar for a persisted sub-agent transcript. It captures
// the execution identity that must stay stable for continuation/fork.
type SubagentMeta struct {
	Ref       string         `json:"ref"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Status    SubagentStatus `json:"status"`
	Outcome   string         `json:"outcome,omitempty"`
	Retryable bool           `json:"retryable,omitempty"`
	ErrorCode string         `json:"errorCode,omitempty"`
	// PartialSummary is the bounded last-activity snapshot written by orphan
	// reconciliation when a crash-leftover running record is rewritten to
	// interrupted (tl2044). At that moment the parent lease is held and the
	// child process is gone, so the transcript is final and safe to summarize:
	// the snapshot carries the latest assistant text or, when none was produced,
	// the last tool-activity projection plus the transcript path. Empty when the
	// transcript is missing or holds nothing extractable — the interrupted
	// outcome itself is the load-bearing part. Consumers outside this package
	// read it as a display fallback; read_subagent_result always re-extracts
	// from the transcript and does not depend on this field.
	PartialSummary string `json:"partialSummary,omitempty"`
	Kind           string `json:"kind"` // task | skill
	Name           string `json:"name"`
	// Description is the human-readable dispatch line (task 工具的 description
	// 入参, tl1209). Display-only: panels prefer it over Name so same-profile
	// runs are distinguishable. Deliberately NOT part of the continuation
	// identity — validateMeta never compares it, so a continue_from with a
	// different description is still accepted.
	Description      string   `json:"description,omitempty"`
	WorkspaceRoot    string   `json:"workspaceRoot"`
	ParentSession    string   `json:"parentSession,omitempty"`
	ParentToolCallID string   `json:"parentToolCallId,omitempty"`
	ForkedFrom       string   `json:"forkedFrom,omitempty"`
	SystemPromptHash string   `json:"systemPromptHash"`
	ToolScope        []string `json:"toolScope"`
	ToolSchemaHash   string   `json:"toolSchemaHash"`
	Model            string   `json:"model"`
	Effort           string   `json:"effort"`
	// Profile, ReadOnly, CallTools, WritePaths record the original worker grant
	// so terminal wake (send_message / desktop input) can reconstruct the run
	// without requiring the caller to repeat launch parameters, while recomputing
	// permissions against the parent's current mode (tl1950).
	Profile    string   `json:"profile,omitempty"`
	ReadOnly   bool     `json:"readOnly,omitempty"`
	CallTools  []string `json:"callTools,omitempty"`
	WritePaths []string `json:"writePaths,omitempty"`
	// Round counts how many execution rounds this subagent ref has started (1 on
	// fresh dispatch, incremented on each continuation/wake).
	Round int `json:"round,omitempty"`
	// ExecutionID uniquely identifies the active or most recent execution
	// generation for this ref (tl1950). Delayed terminal writes, autosaves, and
	// cancel requests from an older generation check this ID so they cannot
	// clobber or kill a newly woken execution.
	ExecutionID string `json:"executionId,omitempty"`
	// Capsule records what context this run was given; CapsuleHash is its
	// stable identity for comparing two runs.
	Capsule     ContextCapsule `json:"capsule"`
	CapsuleHash string         `json:"capsuleHash"`
}

// ErrStaleSubagentExecution is returned when a delayed status/outcome write
// arrives for an execution generation that has already been superseded by a
// newer run of the same subagent ref.
var ErrStaleSubagentExecution = errors.New("subagent execution has been superseded by a newer run")

// subagentProcessStart approximates this process's start time (tl1952). Package
// init runs within milliseconds of process start, which is close enough for the
// cold-recovery freshness rule: a persisted record whose sub-session was last
// touched before this moment cannot have been written by a run of this process,
// so it can only be a crash leftover from a previous process. Tests override it
// per store via WithProcessStart.
var subagentProcessStart = time.Now()

// subagentMetaDecodeError distinguishes malformed metadata content from file
// I/O failures. Cleanup may safely skip one undecodable record, but storage
// errors must remain visible because they can affect every subagent record.
type subagentMetaDecodeError struct {
	ref string
	err error
}

func (e *subagentMetaDecodeError) Error() string {
	return fmt.Sprintf("decode subagent metadata %q: %v", e.ref, e.err)
}

func (e *subagentMetaDecodeError) Unwrap() error { return e.err }

func isSubagentMetaDecodeError(err error) bool {
	var decodeErr *subagentMetaDecodeError
	return errors.As(err, &decodeErr)
}

// SubagentSpec describes the current invocation identity.
type SubagentSpec struct {
	Kind string
	Name string
	// Description is the display-only dispatch line (tl1209). It lands on the
	// sidecar meta but stays outside the continuation identity — see
	// SubagentMeta.Description.
	Description      string
	WorkspaceRoot    string
	ParentSession    string
	ParentToolCallID string
	SystemPrompt     string
	Registry         *tool.Registry
	ToolContext      context.Context
	Model            string
	Effort           string
	Profile          string
	ReadOnly         bool
	CallTools        []string
	WritePaths       []string
	// ResumedFrom feeds the context capsule; it does not change how the
	// transcript itself is stored.
	ResumedFrom string
}

// SubagentRun is a prepared transcript run. Call Release exactly once.
type SubagentRun struct {
	Ref         string
	ExecutionID string
	Session     *Session
	Meta        SubagentMeta
	ForkedFrom  string

	store             *SubagentStore
	release           func()
	terminalPersisted bool
	// agentID is the stable identifier surfaced in failure handbacks: equals
	// Ref for persisted runs, or falls back to the parent tool call ID / a
	// generated ephemeral ID when Ref is empty.
	agentID string
	// runStartMessages records the session message count at the start of this
	// run so failure partial-output extraction only reads text produced during
	// the failed run rather than an already-delivered continue_from turn.
	runStartMessages int
}

// effectiveAgentID returns the subagent identifier to include in failure
// handbacks (Ref when persisted, otherwise the run's fallback agentID).
func (r *SubagentRun) effectiveAgentID() string {
	if r == nil {
		return ""
	}
	if ref := strings.TrimSpace(r.Ref); ref != "" {
		return ref
	}
	return strings.TrimSpace(r.agentID)
}

// transcriptPath returns the on-disk full-transcript path for a persisted run
// (empty for ephemeral runs without a ref or store). Surfaced in partial-output
// recovery and failure handbacks so the parent model can be pointed at the
// real-time persisted transcript even when no assistant prose was produced
// (tl2044).
func (r *SubagentRun) transcriptPath() string {
	if r == nil || r.store == nil || strings.TrimSpace(r.Ref) == "" {
		return ""
	}
	return r.store.sessionPath(r.Ref)
}

// ensureAgentID binds a non-empty agentID onto the run so ephemeral runs
// (empty Ref) still carry an identifiable agentId in failure handbacks.
func (r *SubagentRun) ensureAgentID(parentToolCallID string) {
	if r == nil {
		return
	}
	if ref := strings.TrimSpace(r.Ref); ref != "" {
		r.agentID = ref
		return
	}
	if strings.TrimSpace(r.agentID) != "" {
		return
	}
	if id := strings.TrimSpace(parentToolCallID); id != "" {
		r.agentID = id
		return
	}
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err == nil {
		r.agentID = "ephemeral_" + hex.EncodeToString(buf[:])
		return
	}
	r.agentID = "ephemeral"
}

// markRunStart records the session's pre-run message boundary so failure
// partial-output recovery only considers messages written in this run.
func (r *SubagentRun) markRunStart() {
	if r == nil || r.Session == nil {
		return
	}
	r.runStartMessages = len(r.Session.Snapshot())
}

// SubagentArtifact is a persisted sub-agent transcript and metadata pair owned
// by a parent session. One file may be missing after a crash; lifecycle cleanup
// should operate on the paths that exist.
type SubagentArtifact struct {
	Ref         string
	SessionPath string
	MetaPath    string
	Meta        SubagentMeta
}

func (r *SubagentRun) Release() {
	if r != nil && r.release != nil {
		r.release()
		r.release = nil
	}
}

// EphemeralSubagentRun is a non-persisted run for callers without an owning
// parent session — e.g. headless `reasonix run`, which never mints a session
// path. Its empty Ref makes the store's MarkRunning/SaveCompleted/SaveFailed
// methods no-op and keeps FormatSubagentResult from emitting a transcript
// reference, so the sub-agent behaves exactly as it did before persisted
// transcripts existed. It holds no lock, so Release is a no-op.
func EphemeralSubagentRun(systemPrompt string) *SubagentRun {
	return &SubagentRun{Session: NewSession(systemPrompt)}
}

// SubagentStore persists sub-agent transcripts under config.SessionDir()/subagents.
// Its locks are process-local; cross-process mutation is intentionally out of v1.
type SubagentStore struct {
	dir                string
	destroyed          func(parentSession string) bool
	parentSessionProbe func(sessionPath string) bool

	// startedAt is the freshness baseline for the cold-recovery rule (tl1952):
	// a record still marked running whose sub-session was last updated before
	// this moment is treated as a crash leftover and may be resumed.
	startedAt time.Time

	// cleanupBeforeReread is a test seam for deterministic lease interleavings.
	cleanupBeforeReread func(parentSession, ref string)

	mu     sync.Mutex
	locked map[string]string // ref -> active executionID
}

func NewSubagentStore(dir string) *SubagentStore {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return &SubagentStore{dir: dir, startedAt: subagentProcessStart, locked: map[string]string{}}
}

// WithProcessStart overrides the freshness baseline used by the cold-recovery
// rule (tl1952). Production callers inherit subagentProcessStart (package init,
// ≈ process start); tests use this seam for deterministic freshness verdicts.
func (s *SubagentStore) WithProcessStart(t time.Time) *SubagentStore {
	if s != nil {
		s.startedAt = t
	}
	return s
}

// IsLocked reports whether ref currently has an active in-process run or
// terminal cleanup holding the per-ref lease.
func (s *SubagentStore) IsLocked(ref string) bool {
	if s == nil {
		return false
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}
	s.mu.Lock()
	_, ok := s.locked[ref]
	s.mu.Unlock()
	return ok
}

// isCurrentExecution reports whether run is still the authoritative execution
// generation for run.Ref. A delayed callback from an older generation (either
// superseded by an in-memory lock holder or by a newer ExecutionID already
// persisted on disk) returns false so it cannot clobber the newer run.
func (s *SubagentStore) isCurrentExecution(run *SubagentRun) bool {
	if s == nil || run == nil || run.Ref == "" || run.ExecutionID == "" {
		return true
	}
	s.mu.Lock()
	active, locked := s.locked[run.Ref]
	s.mu.Unlock()
	if locked && active != "" && active != run.ExecutionID {
		return false
	}
	if diskMeta, err := s.LoadMeta(run.Ref); err == nil {
		if diskMeta.ExecutionID != "" && diskMeta.ExecutionID != run.ExecutionID {
			return false
		}
	}
	return true
}

// WithDestroyedChecker makes saves for destroyed parent sessions no-op. This is
// used when a background sub-agent is cancelled because its parent session was
// cleared or moved out of active history.
func (s *SubagentStore) WithDestroyedChecker(fn func(parentSession string) bool) *SubagentStore {
	if s != nil {
		s.destroyed = fn
	}
	return s
}

// WithParentSessionProbe installs a process-local liveness check used before
// stale cleanup probes a parent transcript lease. Desktop supplies this for
// tabs and builds that are live before their durable lease is bound. A nil
// probe preserves the lease-only behavior used by CLI and server frontends.
func (s *SubagentStore) WithParentSessionProbe(fn func(sessionPath string) bool) *SubagentStore {
	if s != nil {
		s.parentSessionProbe = fn
	}
	return s
}

// ListSubagentsByParent returns persisted sub-agent artifacts whose metadata
// declares the given parent session owner.
func ListSubagentsByParent(sessionDir, parentSession string) ([]SubagentArtifact, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionDir, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", sessionDir)
	}
	parentSession = strings.TrimSpace(parentSession)
	if strings.TrimSpace(sessionDir) == "" || parentSession == "" {
		return nil, nil
	}
	dir := filepath.Join(sessionDir, "subagents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := []SubagentArtifact{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		ref := strings.TrimSuffix(entry.Name(), ".meta.json")
		if !validSubagentRef(ref) {
			continue
		}
		metaPath := filepath.Join(dir, entry.Name())
		data, err := fileencoding.ReadFileUTF8(metaPath)
		if err != nil {
			return nil, err
		}
		var meta SubagentMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			continue
		}
		if strings.TrimSpace(meta.ParentSession) != parentSession {
			continue
		}
		out = append(out, SubagentArtifact{
			Ref:         ref,
			SessionPath: filepath.Join(dir, ref+".jsonl"),
			MetaPath:    metaPath,
			Meta:        meta,
		})
	}
	return out, nil
}

// DeleteSubagentsByParent permanently removes sub-agent artifacts owned by a
// parent session, running ones included — session-destroy paths rely on the
// sweep reaching still-attached children. Missing counterpart files are
// ignored.
func DeleteSubagentsByParent(sessionDir, parentSession string) error {
	artifacts, err := ListSubagentsByParent(sessionDir, parentSession)
	if err != nil {
		return err
	}
	for _, artifact := range artifacts {
		if err := removeSubagentArtifactFiles(artifact); err != nil {
			return err
		}
	}
	return nil
}

// DeleteEndedSubagents permanently removes every non-running sub-agent
// artifact owned by a parent session and returns how many records were
// removed. Running invocations are left untouched — their transcripts are
// still being written. Like DeleteSubagentsByParent, cleanup converges on the
// fully-deleted state: a retry after a partial failure re-lists whatever
// remains, and missing counterpart files are tolerated rather than fatal.
func DeleteEndedSubagents(sessionDir, parentSession string) (int, error) {
	artifacts, err := ListSubagentsByParent(sessionDir, parentSession)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, artifact := range artifacts {
		if artifact.Meta.Status == SubagentRunning {
			continue
		}
		if err := removeSubagentArtifactFiles(artifact); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// DeleteSubagentArtifact permanently removes one sub-agent artifact owned by
// the given parent session. The ref must appear in the parent's own artifact
// list — membership is proven before any path is built, so a traversal-shaped
// ref can only fail with "not found". A record still marked running is
// refused: its transcript is being written, and deleting it mid-run would
// strand the writer. (The listing snapshot can theoretically race a
// continuation that flips a terminal record back to running; the window is a
// single re-list, and the resumed save then fails loudly instead of
// corrupting anything.) The remove itself is convergent — transcript,
// sidecars, and metadata each tolerate already being gone, so a retry after a
// partial failure finishes the job.
func DeleteSubagentArtifact(sessionDir, parentSession, ref string) error {
	artifacts, err := ListSubagentsByParent(sessionDir, parentSession)
	if err != nil {
		return err
	}
	for _, artifact := range artifacts {
		if artifact.Ref != ref {
			continue
		}
		if artifact.Meta.Status == SubagentRunning {
			return fmt.Errorf("subagent %q is still running", ref)
		}
		return removeSubagentArtifactFiles(artifact)
	}
	return fmt.Errorf("subagent %q does not belong to this session", ref)
}

// removeSubagentArtifactFiles deletes one artifact's transcript, its sidecars,
// its metadata, and its mailbox directory (任务616: pending and delivered
// messages alike — the record is gone, not merely hidden). Sub-agent saves
// are single-file today, but sidecars are swept (event log, event index, …)
// so no earlier build's artifacts survive the delete; files that are already
// gone are not an error.
func removeSubagentArtifactFiles(artifact SubagentArtifact) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(artifact.SessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", artifact.SessionPath)
	}
	if strings.Contains(artifact.MetaPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", artifact.MetaPath)
	}
	paths := []string{artifact.SessionPath, artifact.MetaPath}
	paths = append(paths, store.SessionSidecarFiles(artifact.SessionPath)...)
	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	// 任务616: sweep the mailbox last so a failure above keeps the messages
	// recoverable. RemoveAll on an absent directory is nil.
	if artifact.Ref != "" && artifact.SessionPath != "" {
		mailboxDir := filepath.Join(filepath.Dir(artifact.SessionPath), subagentmailbox.MailboxDirName(artifact.Ref))
		if err := os.RemoveAll(mailboxDir); err != nil {
			return err
		}
	}
	return nil
}

// CleanupStaleRunning marks persisted running sub-agents as interrupted while
// holding each parent transcript's session lease. A live parent in this or
// another process therefore keeps its children untouched, while crash leftovers
// remain repairable before this process accepts new background work.
func (s *SubagentStore) CleanupStaleRunning() (int, error) {
	if s == nil {
		return 0, nil
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(s.dir, "..") {
		return 0, fmt.Errorf("invalid path %q: traversal not allowed", s.dir)
	}
	// On Windows, os.ReadDir can report ERROR_DIRECTORY as an IsNotExist
	// error when the store path exists but is a regular file. Check the leaf
	// first so a malformed store remains a startup error instead of being
	// mistaken for an absent store.
	info, err := os.Stat(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("subagent store path %q is not a directory", s.dir)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		// Windows reports a non-directory at this path as ENOENT, so a plain
		// IsNotExist check would silently accept a corrupt store instead of
		// surfacing it. Only treat it as "no store yet" when nothing is there.
		if os.IsNotExist(err) {
			if _, statErr := os.Lstat(s.dir); statErr != nil {
				return 0, nil
			}
		}
		return 0, err
	}
	type staleParent struct {
		sessionPath string
		refs        []string
	}
	parents := map[string]*staleParent{}
	// Task 363 (boot 治理·并发解锁): collect the valid refs first, then load
	// their metadata under a bounded worker pool. The reads are independent
	// and read-only, but on a cold first touch each file can cost tens of
	// milliseconds (Windows AV / cold cache measured ~20ms/file on a real
	// store: 46 meta files ≈ 0.7-1.0s serialized) and this scan runs on every
	// boot inside the boot agent:tools stage. Aggregation below stays in
	// ReadDir order, so the first fatal I/O error and the resulting parents
	// map are exactly what the serialized loop produced.
	var refs []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		ref := strings.TrimSuffix(entry.Name(), ".meta.json")
		if validSubagentRef(ref) {
			refs = append(refs, ref)
		}
	}
	metas := make([]SubagentMeta, len(refs))
	metaErrs := make([]error, len(refs))
	const metaScanWorkers = 8
	workers := metaScanWorkers
	if workers > len(refs) {
		workers = len(refs)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := w; i < len(refs); i += workers {
				metas[i], metaErrs[i] = s.LoadMeta(refs[i])
			}
		}(w)
	}
	wg.Wait()
	for i, ref := range refs {
		if err := metaErrs[i]; err != nil {
			// A corrupt metadata file (truncated write, killed process) must
			// not abort startup. Skip all content decode failures, including
			// errors from custom field decoders such as time.Time, while genuine
			// file I/O errors remain fatal so storage problems stay visible.
			if isSubagentMetaDecodeError(err) {
				continue
			}
			return 0, err
		}
		meta := metas[i]
		if meta.Status != SubagentRunning {
			continue
		}
		parentSession := strings.TrimSpace(meta.ParentSession)
		sessionPath, ok := s.parentSessionPath(parentSession)
		if !ok {
			// Old or malformed metadata without a provable parent cannot
			// authorize a destructive lifecycle rewrite.
			continue
		}
		parent := parents[parentSession]
		if parent == nil {
			parent = &staleParent{sessionPath: sessionPath}
			parents[parentSession] = parent
		}
		parent.refs = append(parent.refs, ref)
	}

	parentIDs := make([]string, 0, len(parents))
	for parentID := range parents {
		parentIDs = append(parentIDs, parentID)
	}
	sort.Strings(parentIDs)

	now := time.Now().UTC()
	cleaned := 0
	for _, parentID := range parentIDs {
		parent := parents[parentID]
		if s.parentSessionProbe != nil && s.parentSessionProbe(parent.sessionPath) {
			continue
		}
		lease, err := TryAcquireSessionLease(parent.sessionPath)
		if errors.Is(err, ErrSessionLeaseHeld) {
			continue
		}
		if err != nil {
			return cleaned, fmt.Errorf("acquire parent session lease %q: %w", parentID, err)
		}
		for _, ref := range parent.refs {
			if s.cleanupBeforeReread != nil {
				s.cleanupBeforeReread(parentID, ref)
			}
			// Re-read after acquiring the parent lease: the former owner may
			// have completed the child between the initial scan and handoff.
			meta, err := s.LoadMeta(ref)
			if err != nil {
				if isSubagentMetaDecodeError(err) {
					continue
				}
				lease.Release()
				return cleaned, err
			}
			if meta.Status != SubagentRunning || strings.TrimSpace(meta.ParentSession) != parentID {
				continue
			}
			// tl2044 中断终笔: a crash leftover gets its terminal outcome written
			// here instead of only a status flip — the parent lease is held and
			// the child process is gone, so the transcript is no longer growing
			// and this is the safe write window (zcode writeStoppedAgentArtifacts
			// 思想: commit the terminal state first; artifact extraction failure
			// must not block the rewrite).
			meta.Status = SubagentInterrupted
			meta.Outcome = string(SubagentOutcomeCancelled)
			if summary := s.interruptedPartialSummary(ref); summary != "" {
				meta.PartialSummary = summary
			}
			meta.UpdatedAt = now
			if err := s.saveMeta(meta); err != nil {
				lease.Release()
				return cleaned, err
			}
			cleaned++
		}
		lease.Release()
	}
	return cleaned, nil
}

// interruptedPartialSummary extracts the bounded last-activity snapshot from a
// crash-leftover subagent transcript for the orphan-reconciliation terminal
// rewrite (tl2044). Read-only over data already on disk; extraction failure
// (missing transcript, undecodable tail) returns "" and never blocks the
// interrupted outcome itself — matching the zcode writeStoppedAgentArtifacts
// contract that artifact work must not block the terminal transition.
func (s *SubagentStore) interruptedPartialSummary(ref string) string {
	if s == nil {
		return ""
	}
	sess, err := LoadSession(s.sessionPath(ref))
	if err != nil {
		return ""
	}
	return latestSubagentPartialAnswer(sess, 0, s.sessionPath(ref))
}

func (s *SubagentStore) parentSessionPath(parentSession string) (string, bool) {
	parentSession = strings.TrimSpace(parentSession)
	if parentSession == "" || parentSession == "." || parentSession == ".." || filepath.Base(parentSession) != parentSession {
		return "", false
	}
	return filepath.Join(filepath.Dir(s.dir), parentSession+".jsonl"), true
}

func (s *SubagentStore) PrepareFresh(spec SubagentSpec) (*SubagentRun, error) {
	if s == nil {
		return nil, fmt.Errorf("subagent transcript store is required")
	}
	if err := requireParentSession(spec); err != nil {
		return nil, err
	}
	ref, err := s.newRef()
	if err != nil {
		return nil, err
	}
	execID, err := newExecutionID()
	if err != nil {
		return nil, err
	}
	release, err := s.lock(ref, execID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	meta := metaFromSpec(ref, SubagentRunning, now, now, spec)
	meta.ExecutionID = execID
	// tl1435: persist the running meta at dispatch, not only at the terminal
	// save. The right-dock subagent panel and the capsule read the persisted
	// directory (ListSubagentsByParent) as their ended source; a child whose
	// dispatch never produces a session-transcript card — workflow node
	// execution is the live case (internal/workflow runner.go calls
	// TaskTool.Execute outside any turn) — was therefore invisible while
	// running and only surfaced once SaveOutcome landed. PrepareContinue
	// already re-persists the running state for the same reason ("re-acquire
	// the running state … so a resumed transcript is visible as active"), so
	// fresh dispatches now meet it there. Crash leftovers keep their
	// existing repair path: CleanupStaleRunning marks them interrupted once
	// the parent session probe and lease prove nobody owns them. A failed
	// persist fails the dispatch (PrepareContinue precedent): an invisible
	// child is exactly the defect this fixes, so degrading to a silent run
	// would reintroduce it. A parent the destroyed checker already reports
	// gone keeps the terminal-save contract (saves are no-ops, nothing lands
	// on disk), so the dispatch stays disk-silent there too.
	if !(s.destroyed != nil && s.destroyed(meta.ParentSession)) {
		if err := s.saveMeta(meta); err != nil {
			release()
			return nil, fmt.Errorf("mark new subagent %q running: %w", ref, err)
		}
	}
	return &SubagentRun{Ref: ref, ExecutionID: execID, Session: NewSession(spec.SystemPrompt), Meta: meta, store: s, release: release}, nil
}

func (s *SubagentStore) PrepareContinue(ref string, spec SubagentSpec) (*SubagentRun, error) {
	if s == nil {
		return nil, fmt.Errorf("subagent continuation is not available in this session")
	}
	if err := requireParentSession(spec); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("continue_from requires a subagent reference")
	}
	execID, err := newExecutionID()
	if err != nil {
		return nil, err
	}
	release, err := s.lock(ref, execID)
	if err != nil {
		return nil, err
	}
	meta, err := s.LoadMeta(ref)
	if err != nil {
		release()
		return nil, err
	}
	if strings.TrimSpace(meta.ParentSession) != strings.TrimSpace(spec.ParentSession) {
		release()
		return s.prepareContinueFromAncestor(ref, spec)
	}
	if err := validateContinueOwner(meta, spec); err != nil {
		release()
		return nil, err
	}
	if err := s.validateMeta(meta, spec); err != nil {
		release()
		return nil, err
	}
	sess, err := LoadSession(s.sessionPath(ref))
	if err != nil {
		release()
		return nil, fmt.Errorf("load subagent transcript %q: %w", ref, err)
	}
	if !hasPersistedHistoryMessage(sess) {
		release()
		return nil, fmt.Errorf("subagent reference %q has no persisted history messages and cannot be continued; run a fresh subagent instead", ref)
	}
	// Recompute and refresh mutable execution fields (model, effort, tool scope,
	// permissions, capsule) from the parent's current spec while preserving the
	// ref's identity and incrementing its round counter (tl1950).
	// Re-acquire the running state while holding the per-ref lease so a resumed
	// transcript is visible as active and stale cleanup cannot mark it
	// interrupted while the continuation is executing.
	meta = refreshMetaForContinue(meta, spec, time.Now().UTC())
	meta.ExecutionID = execID
	if err := s.saveMeta(meta); err != nil {
		release()
		return nil, fmt.Errorf("mark resumed subagent %q running: %w", ref, err)
	}
	return &SubagentRun{Ref: ref, ExecutionID: execID, Session: sess, Meta: meta, store: s, release: release}, nil
}

func (s *SubagentStore) PrepareLegacyForkFrom(ref string, spec SubagentSpec) (*SubagentRun, error) {
	if s == nil {
		return nil, fmt.Errorf("subagent continuation is not available in this session")
	}
	if err := requireParentSession(spec); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, fmt.Errorf("fork_from requires a subagent reference")
	}
	probeExecID, err := newExecutionID()
	if err != nil {
		return nil, err
	}
	release, err := s.lock(ref, probeExecID)
	if err != nil {
		return nil, err
	}
	meta, err := s.LoadMeta(ref)
	if err != nil {
		release()
		return nil, err
	}
	owner := strings.TrimSpace(meta.ParentSession)
	current := strings.TrimSpace(spec.ParentSession)
	if owner == "" {
		release()
		return nil, fmt.Errorf("subagent reference %q has no parent session; run a fresh subagent instead", ref)
	}
	if owner == current {
		release()
		if err := s.validateMeta(meta, spec); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("fork_from cannot be safely converted for subagent reference %q in the current conversation; use continue_from to continue it in place or start a fresh subagent for independent work", ref)
	}
	release()
	return s.PrepareContinue(ref, spec)
}

func (s *SubagentStore) prepareContinueFromAncestor(sourceRef string, spec SubagentSpec) (*SubagentRun, error) {
	sourceRef, err := s.nearestLineageSource(sourceRef, spec)
	if err != nil {
		return nil, err
	}
	copies, err := s.compatibleCopiesFromSource(sourceRef, spec)
	if err != nil {
		return nil, err
	}
	switch len(copies) {
	case 0:
		return s.prepareFork(sourceRef, spec)
	case 1:
		run, err := s.PrepareContinue(copies[0].Ref, spec)
		if err != nil {
			return nil, err
		}
		run.ForkedFrom = sourceRef
		return run, nil
	default:
		return nil, fmt.Errorf("subagent reference %q has multiple copied transcripts in current parent session %q", sourceRef, spec.ParentSession)
	}
}

func (s *SubagentStore) nearestLineageSource(requestedRef string, spec SubagentSpec) (string, error) {
	ancestors, err := s.sessionAncestors(spec.ParentSession)
	if err != nil {
		return "", err
	}
	for _, ancestor := range ancestors {
		artifacts, err := ListSubagentsByParent(filepath.Dir(s.dir), ancestor)
		if err != nil {
			return "", err
		}
		var candidates []SubagentArtifact
		for _, artifact := range artifacts {
			if artifact.Ref == requestedRef || s.derivesFrom(artifact.Meta, requestedRef) {
				candidates = append(candidates, artifact)
			}
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("subagent reference %q has multiple candidate transcripts in ancestor parent session %q", requestedRef, ancestor)
		}
		if len(candidates) == 1 {
			if err := s.validateMeta(candidates[0].Meta, spec); err != nil {
				return "", err
			}
			return candidates[0].Ref, nil
		}
	}
	return "", fmt.Errorf("subagent reference %q is not in current parent session %q lineage", requestedRef, spec.ParentSession)
}

func (s *SubagentStore) sessionAncestors(current string) ([]string, error) {
	current = strings.TrimSpace(current)
	if current == "" {
		return nil, nil
	}
	var ancestors []string
	seen := map[string]bool{}
	for cursor := current; cursor != ""; {
		if seen[cursor] {
			return nil, fmt.Errorf("cycle at session %q", cursor)
		}
		seen[cursor] = true
		// Route through parentSessionPath so both the caller-provided id and
		// every parent id read from disk metadata get the same bare-filename
		// validation — a raw Join would let "../"-shaped ids escape the
		// session directory.
		metaPath, valid := s.parentSessionPath(cursor)
		if !valid {
			return nil, fmt.Errorf("invalid session identifier %q", cursor)
		}
		meta, ok, err := LoadBranchMeta(metaPath)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("missing branch metadata for session %q", cursor)
		}
		if strings.TrimSpace(meta.ID) != cursor {
			return nil, fmt.Errorf("branch metadata for session %q declares id %q", cursor, meta.ID)
		}
		parent := strings.TrimSpace(meta.ParentID)
		if parent == "" {
			break
		}
		ancestors = append(ancestors, parent)
		cursor = parent
	}
	return ancestors, nil
}

func (s *SubagentStore) derivesFrom(meta SubagentMeta, sourceRef string) bool {
	sourceRef = strings.TrimSpace(sourceRef)
	seen := map[string]bool{}
	for cursor := strings.TrimSpace(meta.ForkedFrom); cursor != ""; {
		if cursor == sourceRef {
			return true
		}
		if seen[cursor] {
			return false
		}
		seen[cursor] = true
		parent, err := s.LoadMeta(cursor)
		if err != nil {
			return false
		}
		cursor = strings.TrimSpace(parent.ForkedFrom)
	}
	return false
}

func (s *SubagentStore) compatibleCopiesFromSource(sourceRef string, spec SubagentSpec) ([]SubagentArtifact, error) {
	artifacts, err := ListSubagentsByParent(filepath.Dir(s.dir), spec.ParentSession)
	if err != nil {
		return nil, err
	}
	var copies []SubagentArtifact
	for _, artifact := range artifacts {
		if strings.TrimSpace(artifact.Meta.ForkedFrom) != sourceRef {
			continue
		}
		if err := s.validateMeta(artifact.Meta, spec); err != nil {
			return nil, err
		}
		copies = append(copies, artifact)
	}
	return copies, nil
}

func (s *SubagentStore) prepareFork(ref string, spec SubagentSpec) (*SubagentRun, error) {
	if s == nil {
		return nil, fmt.Errorf("subagent continuation is not available in this session")
	}
	if err := requireParentSession(spec); err != nil {
		return nil, err
	}
	sourceRef := strings.TrimSpace(ref)
	if sourceRef == "" {
		return nil, fmt.Errorf("subagent copy requires a source reference")
	}
	sourceExecID, err := newExecutionID()
	if err != nil {
		return nil, err
	}
	sourceRelease, err := s.lock(sourceRef, sourceExecID)
	if err != nil {
		return nil, err
	}
	meta, err := s.LoadMeta(sourceRef)
	if err != nil {
		sourceRelease()
		return nil, err
	}
	if strings.TrimSpace(meta.ParentSession) == "" {
		sourceRelease()
		return nil, fmt.Errorf("subagent reference %q has no parent session; run a fresh subagent instead", sourceRef)
	}
	if err := s.validateMeta(meta, spec); err != nil {
		sourceRelease()
		return nil, err
	}
	if err := s.validateForkOwner(meta, spec); err != nil {
		sourceRelease()
		return nil, err
	}
	sess, err := LoadSession(s.sessionPath(sourceRef))
	if err != nil {
		sourceRelease()
		return nil, fmt.Errorf("load subagent transcript %q: %w", sourceRef, err)
	}
	if !hasPersistedHistoryMessage(sess) {
		sourceRelease()
		return nil, fmt.Errorf("subagent reference %q has no persisted history messages and cannot be continued; run a fresh subagent instead", sourceRef)
	}
	sourceRelease()
	newRef, err := s.newRef()
	if err != nil {
		return nil, err
	}
	newExecID, err := newExecutionID()
	if err != nil {
		return nil, err
	}
	newRelease, err := s.lock(newRef, newExecID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	newMeta := metaFromSpec(newRef, SubagentRunning, now, now, spec)
	newMeta.ForkedFrom = sourceRef
	newMeta.ExecutionID = newExecID
	return &SubagentRun{Ref: newRef, ExecutionID: newExecID, Session: sess, Meta: newMeta, ForkedFrom: sourceRef, store: s, release: newRelease}, nil
}

func (s *SubagentStore) MarkRunning(run *SubagentRun) error {
	if s == nil || run == nil || run.Ref == "" {
		return nil
	}
	if s.parentDestroyed(run) {
		return nil
	}
	if !s.isCurrentExecution(run) {
		return fmt.Errorf("%w: subagent %q execution %q", ErrStaleSubagentExecution, run.Ref, run.ExecutionID)
	}
	meta := run.Meta
	meta.Status = SubagentRunning
	if run.ExecutionID != "" {
		meta.ExecutionID = run.ExecutionID
	}
	meta.UpdatedAt = time.Now().UTC()
	return s.saveMeta(meta)
}

// ensureBranchCreatedAt seeds the session list sidecar before the first
// transcript save. Subagent transcripts are written only on completion, so
// Session.Save would otherwise backfill BranchMeta.CreatedAt with the save
// moment (completion time). The real start time already lives on run.Meta.
func (s *SubagentStore) ensureBranchCreatedAt(run *SubagentRun) error {
	if s == nil || run == nil || run.Ref == "" {
		return nil
	}
	path := s.sessionPath(run.Ref)
	if _, ok, err := LoadBranchMeta(path); err != nil {
		return err
	} else if ok {
		return nil
	}
	created := run.Meta.CreatedAt.UTC()
	if created.IsZero() {
		created = time.Now().UTC()
	}
	return SaveBranchMetaPreserveUpdated(path, BranchMeta{
		ID:        BranchID(path),
		CreatedAt: created,
	})
}

func (s *SubagentStore) LoadMeta(ref string) (SubagentMeta, error) {
	var meta SubagentMeta
	if !validSubagentRef(ref) {
		return meta, fmt.Errorf("invalid subagent reference %q", ref)
	}
	data, err := fileencoding.ReadFileUTF8(s.metaPath(ref))
	if err != nil {
		return meta, fmt.Errorf("load subagent metadata %q: %w", ref, err)
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, &subagentMetaDecodeError{ref: ref, err: err}
	}
	return meta, nil
}

// validateMeta enforces ONLY the hard safety boundaries for continuing/forking a
// persisted sub-agent transcript (tl1950):
//   - it must not currently be running, unless it qualifies as a crash leftover
//     under the cold-recovery freshness rule (tl1952, staleRunningRecoverable);
//   - it must belong to the same WorkspaceRoot (ParentSession/ancestor lineage is
//     verified separately by validateContinueOwner / validateForkOwner).
//
// Interrupted and failed sub-agents are allowed to resume as long as the disk
// transcript has at least one non-system history message (checked after
// LoadSession). Mutable execution attributes (model, effort, tool scope/schema,
// system prompt, permission mode) are recomputed and refreshed on resume rather
// than hard-rejected.
func (s *SubagentStore) validateMeta(meta SubagentMeta, spec SubagentSpec) error {
	if meta.Status == SubagentRunning && !s.staleRunningRecoverable(meta) {
		return fmt.Errorf("subagent reference %q is still in progress", meta.Ref)
	}
	wantWorkspace := strings.TrimSpace(spec.WorkspaceRoot)
	if strings.TrimSpace(meta.WorkspaceRoot) != wantWorkspace {
		return fmt.Errorf("subagent reference %q belongs to workspace %q, current workspace is %q", meta.Ref, meta.WorkspaceRoot, wantWorkspace)
	}
	return nil
}

// staleRunningRecoverable implements the tl1952 cold-recovery safety rule,
// aligned with zcode's design: a record whose metadata still says running is
// only treated as a crash leftover — and therefore resumable — when the
// sub-session's last update predates this process's start. A recent update
// means a run of this process may still be winding down, or another process may
// be writing the record concurrently (two processes opening the same parent is
// unsupported, but the freshness check keeps the failure conservative rather
// than silently resuming under a live writer).
//
// The last update is the newest of: meta.UpdatedAt, the metadata file's mtime,
// and the transcript file's mtime. The mtimes matter because a crashed process
// may have died between the last meta save and the terminal write, leaving the
// transcript newer than the in-file timestamp.
func (s *SubagentStore) staleRunningRecoverable(meta SubagentMeta) bool {
	if s == nil {
		return false
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(s.dir, "..") {
		return false
	}
	metaPath := s.metaPath(meta.Ref)
	sessPath := s.sessionPath(meta.Ref)
	// tl2296 path-injection barrier: guard the exact sink-reaching variables.
	if strings.Contains(metaPath, "..") {
		return false
	}
	if strings.Contains(sessPath, "..") {
		return false
	}
	last := meta.UpdatedAt
	if fi, err := os.Stat(metaPath); err == nil && fi.ModTime().After(last) {
		last = fi.ModTime()
	}
	if fi, err := os.Stat(sessPath); err == nil && fi.ModTime().After(last) {
		last = fi.ModTime()
	}
	return last.Before(s.startedAt)
}

// hasPersistedHistoryMessage reports whether a loaded sub-agent session contains
// at least one non-system conversation message (user/assistant/tool). Empty
// shells (0 messages or only a system prompt) cannot be resumed.
func hasPersistedHistoryMessage(sess *Session) bool {
	if sess == nil {
		return false
	}
	for _, m := range sess.Snapshot() {
		if m.Role != provider.RoleSystem {
			return true
		}
	}
	return false
}

// refreshMetaForContinue recomputes mutable execution metadata from the parent's
// current spec while keeping the ref's creation timestamp, fork lineage, and
// existing description (when the resume request supplies no new description).
func refreshMetaForContinue(prev SubagentMeta, spec SubagentSpec, now time.Time) SubagentMeta {
	refreshed := metaFromSpec(prev.Ref, SubagentRunning, prev.CreatedAt, now, spec)
	refreshed.ForkedFrom = prev.ForkedFrom
	if refreshed.Description == "" {
		refreshed.Description = prev.Description
	}
	if refreshed.Profile == "" {
		refreshed.Profile = prev.Profile
	}
	round := prev.Round
	if round < 1 {
		round = 1
	}
	refreshed.Round = round + 1
	return refreshed
}

func requireParentSession(spec SubagentSpec) error {
	if strings.TrimSpace(spec.ParentSession) == "" {
		return fmt.Errorf("subagent transcript parent session is required")
	}
	return nil
}

func validateContinueOwner(meta SubagentMeta, spec SubagentSpec) error {
	current := strings.TrimSpace(spec.ParentSession)
	owner := strings.TrimSpace(meta.ParentSession)
	if owner == current {
		return nil
	}
	if owner == "" {
		return fmt.Errorf("subagent reference %q has no parent session; run a fresh subagent instead", meta.Ref)
	}
	return fmt.Errorf("subagent reference %q belongs to parent session %q, current parent session is %q", meta.Ref, owner, current)
}

func (s *SubagentStore) validateForkOwner(meta SubagentMeta, spec SubagentSpec) error {
	current := strings.TrimSpace(spec.ParentSession)
	owner := strings.TrimSpace(meta.ParentSession)
	if owner == current {
		return nil
	}
	if owner == "" {
		return fmt.Errorf("subagent reference %q has no parent session; run a fresh subagent instead", meta.Ref)
	}
	ok, err := s.isAncestorSession(owner, current)
	if err != nil {
		return fmt.Errorf("subagent reference %q belongs to parent session %q, but current parent session %q lineage could not be verified: %w", meta.Ref, owner, current, err)
	}
	if ok {
		return nil
	}
	return fmt.Errorf("subagent reference %q belongs to parent session %q, which is not in current parent session %q lineage", meta.Ref, owner, current)
}

func (s *SubagentStore) isAncestorSession(ancestor, current string) (bool, error) {
	ancestor = strings.TrimSpace(ancestor)
	current = strings.TrimSpace(current)
	if ancestor == "" || current == "" {
		return false, nil
	}
	seen := map[string]bool{}
	for cursor := current; cursor != ""; {
		if seen[cursor] {
			return false, fmt.Errorf("cycle at session %q", cursor)
		}
		seen[cursor] = true
		// Route through parentSessionPath so both the caller-provided id and
		// every parent id read from disk metadata get the same bare-filename
		// validation — a raw Join would let "../"-shaped ids escape the
		// session directory.
		metaPath, valid := s.parentSessionPath(cursor)
		if !valid {
			return false, fmt.Errorf("invalid session identifier %q", cursor)
		}
		meta, ok, err := LoadBranchMeta(metaPath)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, fmt.Errorf("missing branch metadata for session %q", cursor)
		}
		if strings.TrimSpace(meta.ID) != cursor {
			return false, fmt.Errorf("branch metadata for session %q declares id %q", cursor, meta.ID)
		}
		if cursor == ancestor {
			return true, nil
		}
		parent := strings.TrimSpace(meta.ParentID)
		cursor = parent
	}
	return false, nil
}

func (s *SubagentStore) lock(ref, execID string) (func(), error) {
	if !validSubagentRef(ref) {
		return nil, fmt.Errorf("invalid subagent reference %q", ref)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, held := s.locked[ref]; held {
		return nil, fmt.Errorf("subagent reference %q is already running; retry after it finishes", ref)
	}
	s.locked[ref] = execID
	return func() {
		s.mu.Lock()
		if cur, ok := s.locked[ref]; ok && (execID == "" || cur == execID) {
			delete(s.locked, ref)
		}
		s.mu.Unlock()
	}, nil
}

func newExecutionID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "exec_" + hex.EncodeToString(b[:]), nil
}

func (s *SubagentStore) newRef() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "sa_" + time.Now().UTC().Format("20060102_150405_000000000") + "_" + hex.EncodeToString(b[:]), nil
}

func (s *SubagentStore) sessionPath(ref string) string { return filepath.Join(s.dir, ref+".jsonl") }
func (s *SubagentStore) metaPath(ref string) string    { return filepath.Join(s.dir, ref+".meta.json") }

func (s *SubagentStore) saveMeta(meta SubagentMeta) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(s.dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", s.dir)
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.dir, ".subagent-meta.*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return fileutil.ReplaceFile(tmpPath, s.metaPath(meta.Ref))
}

func (s *SubagentStore) parentDestroyed(run *SubagentRun) bool {
	if s == nil || s.destroyed == nil || run == nil {
		return false
	}
	return s.destroyed(run.Meta.ParentSession)
}

func validSubagentRef(ref string) bool {
	if !strings.HasPrefix(ref, "sa_") {
		return false
	}
	for _, r := range ref {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func bytesHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
