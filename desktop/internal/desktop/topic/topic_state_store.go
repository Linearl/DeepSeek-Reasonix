package topic

// 迁移自根（tl2013 波1，topic 状态库基座：SQLite 权威 + legacy 镜像桥）；分层归属=域服务。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"

	"reasonix/internal/topicstate"
)

const (
	topicStateLockTimeout      = 2 * time.Second
	topicStateOperationTimeout = 5 * time.Second
)

type TopicStateManager struct {
	mu               sync.Mutex
	scopes           map[string]*topicStateScope
	now              func() time.Time
	operationContext func() (context.Context, context.CancelFunc)
}

type topicStateScope struct {
	mu    sync.Mutex
	root  string
	path  string
	store *topicstate.Store
}

type LegacyTopicSnapshot struct {
	titles     map[string]string
	sources    map[string]string
	createdAts map[string]int64
	autoMeta   map[string]json.RawMessage
	digests    [4]string
	exists     bool
}

var DesktopTopicState = NewTopicStateManager()

// TopicLegacyWriteHookForTest injects deterministic mirror failures after the
// authoritative SQLite transaction has committed. Production leaves it nil.
var TopicLegacyWriteHookForTest func(string) error

func NewTopicStateManager() *TopicStateManager {
	return &TopicStateManager{
		scopes: map[string]*topicStateScope{}, now: time.Now,
		operationContext: newTopicOperationContext,
	}
}

func (m *TopicStateManager) scope(workspaceRoot string) *topicStateScope {
	workspaceRoot = callNormalizeProjectRoot(workspaceRoot)
	path := config.DesktopTopicStatePath(workspaceRoot)
	key := path
	if key == "" {
		key = "missing:" + workspaceRoot
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if scope := m.scopes[key]; scope != nil {
		return scope
	}
	scope := &topicStateScope{root: workspaceRoot, path: path}
	m.scopes[key] = scope
	return scope
}

func (m *TopicStateManager) Close() {
	m.mu.Lock()
	scopes := make([]*topicStateScope, 0, len(m.scopes))
	for _, scope := range m.scopes {
		scopes = append(scopes, scope)
	}
	m.scopes = map[string]*topicStateScope{}
	m.mu.Unlock()
	for _, scope := range scopes {
		scope.mu.Lock()
		if scope.store != nil {
			_ = scope.store.Close()
			scope.store = nil
		}
		scope.mu.Unlock()
	}
}

func (m *TopicStateManager) Snapshot(workspaceRoot string) (topicstate.Snapshot, error) {
	scope := m.scope(workspaceRoot)
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if err := m.ensureOpenLocked(scope); err != nil {
		return topicstate.Snapshot{}, err
	}
	return scope.store.Snapshot(context.Background())
}

// autoMetaRaw returns one topic's raw AutoMeta blob (origin / auto-title
// bookkeeping) for stamp checks. Task 755: the heartbeat origin restore reads
// it to leave an intact stamp alone instead of rewriting it on every build.
func (m *TopicStateManager) AutoMetaRaw(workspaceRoot, topicID string) (json.RawMessage, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil, nil
	}
	snap, err := m.Snapshot(workspaceRoot)
	if err != nil {
		return nil, err
	}
	return snap.Records[topicID].AutoMeta, nil
}

func (m *TopicStateManager) mutate(workspaceRoot string, mutation func(context.Context, *topicstate.Store) (topicstate.State, error), legacyFallback func() error) error {
	scope := m.scope(workspaceRoot)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(scope.path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", scope.path)
	}
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if scope.root != "" && !tabcore.ExistingDirectory(scope.root) {
		return fmt.Errorf("workspace root %q no longer exists", scope.root)
	}
	if scope.path == "" {
		return errors.New("topic state directory is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(scope.path), 0o700); err != nil {
		return err
	}
	lockCtx, cancelLock := context.WithTimeout(context.Background(), topicStateLockTimeout)
	release, err := filelock.Acquire(lockCtx, scope.path+".compat.lock")
	cancelLock()
	if err != nil {
		return err
	}
	defer release()
	if err := m.ensureOpenAndReconcileLocked(scope); err != nil {
		if legacyFallback != nil && LegacyTopicFilesExist(scope.root) && legacyFallbackAllowed(err) {
			slog.Warn("desktop: topic state using legacy write fallback", "scope", TopicScopeKind(scope.root), "error_type", TopicStateErrorType(err))
			return legacyFallback()
		}
		return err
	}
	// Opening/reconciling uses its own context. Start the mutation's budget only
	// after that phase; cold SQLite startup must not hand it an expired context.
	ctx, cancelOperation := m.operationContext()
	defer cancelOperation()
	if _, err := mutation(ctx, scope.store); err != nil {
		return err
	}
	if err := m.mirrorIfPendingLocked(ctx, scope); err != nil {
		// The SQLite mutation is already authoritative. Keep the pending outbox
		// for startup/next-write repair instead of reporting a false rollback.
		slog.Warn("desktop: topic legacy mirror pending", "scope", TopicScopeKind(scope.root), "error_type", TopicStateErrorType(err))
	}
	return nil
}

func (m *TopicStateManager) ensureOpenLocked(scope *topicStateScope) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(scope.path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", scope.path)
	}
	if scope.store != nil {
		return nil
	}
	if scope.path == "" {
		return errors.New("topic state directory is unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(scope.path), 0o700); err != nil {
		return err
	}
	lockCtx, cancelLock := context.WithTimeout(context.Background(), topicStateLockTimeout)
	release, err := filelock.Acquire(lockCtx, scope.path+".compat.lock")
	cancelLock()
	if err != nil {
		return err
	}
	defer release()
	return m.ensureOpenAndReconcileLocked(scope)
}

func (m *TopicStateManager) ensureOpenAndReconcileLocked(scope *topicStateScope) error {
	ctx := context.Background()
	if scope.store == nil {
		store, err := m.openTopicStoreWithRecovery(ctx, scope)
		if err != nil {
			return err
		}
		scope.store = store
	}
	dbSnapshot, err := scope.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	// Publish a pending authoritative snapshot before inspecting legacy digests;
	// otherwise a half-written mirror can look like an old-version edit and roll
	// metadata back into SQLite.
	if dbSnapshot.State.LegacyBridge && dbSnapshot.State.LegacyPendingRevision != 0 {
		if err := m.mirrorIfPendingLocked(ctx, scope); err != nil {
			// SQLite remains readable and authoritative. Do not reconcile the
			// known-partial JSON snapshot, and do not divert a following mutation
			// into the legacy-only fallback path.
			slog.Warn("desktop: topic legacy mirror still pending", "scope", TopicScopeKind(scope.root), "error_type", TopicStateErrorType(err))
			return nil
		}
		dbSnapshot, err = scope.store.Snapshot(ctx)
		if err != nil {
			return err
		}
	}
	legacy, err := ReadLegacyTopicSnapshot(scope.root)
	if err != nil {
		return err
	}
	if legacy.exists && !dbSnapshot.State.LegacyBridge {
		if _, err := scope.store.SetLegacyBridge(ctx); err != nil {
			return err
		}
		dbSnapshot, err = scope.store.Snapshot(ctx)
		if err != nil {
			return err
		}
	}
	if legacy.exists && !legacyDigestsMatch(dbSnapshot.State, legacy.digests) {
		merged := MergeLegacyTopicSnapshot(dbSnapshot.Records, legacy, deletedTopicSet())
		if _, err := scope.store.ReplaceAll(ctx, merged); err != nil {
			return err
		}
	}
	if err := m.mirrorIfPendingLocked(ctx, scope); err != nil {
		// Migration/reconciliation already committed to SQLite. Keep the outbox
		// pending and let this access use the authoritative store.
		slog.Warn("desktop: topic legacy mirror pending after reconcile", "scope", TopicScopeKind(scope.root), "error_type", TopicStateErrorType(err))
	}
	return nil
}

func (m *TopicStateManager) mirrorIfPendingLocked(ctx context.Context, scope *topicStateScope) error {
	snapshot, err := scope.store.Snapshot(ctx)
	if err != nil {
		return err
	}
	if !snapshot.State.LegacyBridge {
		return nil
	}
	deleted := deletedTopicSet()
	pruned := false
	for topicID := range deleted {
		if _, ok := snapshot.Records[topicID]; ok {
			delete(snapshot.Records, topicID)
			pruned = true
		}
	}
	if pruned {
		if _, err := scope.store.ReplaceAll(ctx, snapshot.Records); err != nil {
			return err
		}
		snapshot, err = scope.store.Snapshot(ctx)
		if err != nil {
			return err
		}
	}
	if snapshot.State.LegacyPendingRevision == 0 {
		legacy, err := ReadLegacyTopicSnapshot(scope.root)
		if err != nil {
			return err
		}
		if legacyDigestsMatch(snapshot.State, legacy.digests) {
			return nil
		}
	}
	digests, err := WriteLegacyTopicSnapshot(scope.root, snapshot.Records)
	if err != nil {
		return err
	}
	_, err = scope.store.MarkLegacyExported(ctx, snapshot.State.Revision, digests)
	return err
}

func (m *TopicStateManager) SetTitle(workspaceRoot, topicID, title, source string) error {
	topicID, title, source = strings.TrimSpace(topicID), strings.TrimSpace(title), strings.TrimSpace(source)
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) {
			applyTopicTitle(record, title, source)
		})
	}, func() error { return SetLegacyTopicTitle(workspaceRoot, topicID, title, source) })
}

func (m *TopicStateManager) SetCreatedAt(workspaceRoot, topicID string, createdAt int64) error {
	topicID = strings.TrimSpace(topicID)
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) { record.CreatedAtMS = createdAt })
	}, func() error { return SetLegacyTopicCreatedAt(workspaceRoot, topicID, createdAt) })
}

func (m *TopicStateManager) SetAutoMeta(workspaceRoot, topicID string, value *tabcore.TopicAutoTitleMeta) error {
	topicID = strings.TrimSpace(topicID)
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Update(ctx, topicID, func(record *topicstate.Record) {
			if value == nil {
				record.AutoMeta = nil
				return
			}
			record.AutoMeta = mergeKnownAutoMeta(record.AutoMeta, *value)
		})
	}, func() error { return SetLegacyTopicAutoMeta(workspaceRoot, topicID, value) })
}

func (m *TopicStateManager) Delete(workspaceRoot, topicID string) error {
	topicID = strings.TrimSpace(topicID)
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.Delete(ctx, topicID)
	}, func() error { return DeleteLegacyTopicState(workspaceRoot, topicID) })
}

func (m *TopicStateManager) ReplaceTitles(workspaceRoot string, values map[string]string) error {
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.ReplaceTitles(ctx, values)
	}, func() error { return WriteLegacyStringMap(workspaceRoot, TitlesPath(workspaceRoot), values) })
}

func (m *TopicStateManager) ReplaceSources(workspaceRoot string, values map[string]string) error {
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.ReplaceSources(ctx, values)
	}, func() error { return WriteLegacyStringMap(workspaceRoot, TitleSourcesPath(workspaceRoot), values) })
}

func (m *TopicStateManager) mergeMissingTitleIndex(workspaceRoot string, titles, sources map[string]string) error {
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.MergeMissingTitleIndex(ctx, titles, sources, deletedTopicSet())
	}, func() error {
		return mergeLegacyMissingTitleIndex(workspaceRoot, titles, sources)
	})
}

func (m *TopicStateManager) ReplaceCreatedAts(workspaceRoot string, values map[string]int64) error {
	return m.mutate(workspaceRoot, func(ctx context.Context, store *topicstate.Store) (topicstate.State, error) {
		return store.ReplaceCreatedAts(ctx, values)
	}, func() error { return WriteLegacyInt64Map(workspaceRoot, CreatedAtsPath(workspaceRoot), values) })
}

func LoadTopicTitles(workspaceRoot string) map[string]string {
	values := map[string]string{}
	snapshot, err := DesktopTopicState.Snapshot(workspaceRoot)
	if err != nil {
		legacy, legacyErr := LoadLegacyStringMap(TitlesPath(workspaceRoot))
		logTopicStateReadFallback(workspaceRoot, err, legacyErr, LegacyTopicFilesExist(workspaceRoot))
		for id, title := range legacy {
			values[id] = agent.UserPreviewText(title)
		}
		return values
	}
	for id, record := range snapshot.Records {
		if record.Title != "" {
			values[id] = agent.UserPreviewText(record.Title)
		}
	}
	return values
}

func LoadTopicTitleSources(workspaceRoot string) map[string]string {
	values := map[string]string{}
	snapshot, err := DesktopTopicState.Snapshot(workspaceRoot)
	if err != nil {
		legacy, legacyErr := LoadLegacyStringMap(TitleSourcesPath(workspaceRoot))
		logTopicStateReadFallback(workspaceRoot, err, legacyErr, LegacyTopicFilesExist(workspaceRoot))
		return legacy
	}
	for id, record := range snapshot.Records {
		if record.TitleSource != "" {
			values[id] = record.TitleSource
		}
	}
	return values
}

func LoadTopicCreatedAts(workspaceRoot string) map[string]int64 {
	values := map[string]int64{}
	snapshot, err := DesktopTopicState.Snapshot(workspaceRoot)
	if err != nil {
		legacy, legacyErr := loadLegacyInt64Map(CreatedAtsPath(workspaceRoot))
		logTopicStateReadFallback(workspaceRoot, err, legacyErr, LegacyTopicFilesExist(workspaceRoot))
		return legacy
	}
	for id, record := range snapshot.Records {
		if record.CreatedAtMS > 0 {
			values[id] = record.CreatedAtMS
		}
	}
	return values
}

func LoadTopicAutoTitleMeta(workspaceRoot string) map[string]tabcore.TopicAutoTitleMeta {
	values := map[string]tabcore.TopicAutoTitleMeta{}
	snapshot, err := DesktopTopicState.Snapshot(workspaceRoot)
	if err != nil {
		legacy, legacyErr := LoadLegacyAutoMetaMap(AutoTitleMetaPath(workspaceRoot))
		logTopicStateReadFallback(workspaceRoot, err, legacyErr, LegacyTopicFilesExist(workspaceRoot))
		return legacy
	}
	for id, record := range snapshot.Records {
		var value tabcore.TopicAutoTitleMeta
		if len(record.AutoMeta) > 0 && json.Unmarshal(record.AutoMeta, &value) == nil {
			values[id] = value
		}
	}
	return values
}

func SaveTopicTitleIndex(workspaceRoot string, titles, sources map[string]string) error {
	if titles == nil {
		titles = LoadTopicTitles(workspaceRoot)
	}
	if sources == nil {
		sources = LoadTopicTitleSources(workspaceRoot)
	}
	return DesktopTopicState.mergeMissingTitleIndex(workspaceRoot, titles, sources)
}

func ReadLegacyTopicSnapshot(workspaceRoot string) (LegacyTopicSnapshot, error) {
	snapshot := LegacyTopicSnapshot{
		titles: map[string]string{}, sources: map[string]string{},
		createdAts: map[string]int64{}, autoMeta: map[string]json.RawMessage{},
	}
	paths := LegacyTopicPaths(workspaceRoot)
	for index, path := range paths {
		data, err := tabcore.ReadFileUTF8(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return snapshot, err
		}
		snapshot.exists = true
		snapshot.digests[index] = digestBytes(data)
		var entries map[string]json.RawMessage
		if err := json.Unmarshal(data, &entries); err != nil || entries == nil {
			if err == nil {
				err = errors.New("legacy topic file is not an object")
			}
			return snapshot, fmt.Errorf("decode %s: %w", filepath.Base(path), err)
		}
		for topicID, raw := range entries {
			topicID = strings.TrimSpace(topicID)
			if topicID == "" {
				continue
			}
			switch index {
			case 0:
				var value string
				if json.Unmarshal(raw, &value) == nil {
					snapshot.titles[topicID] = agent.UserPreviewText(value)
				}
			case 1:
				var value string
				if json.Unmarshal(raw, &value) == nil {
					snapshot.sources[topicID] = strings.TrimSpace(value)
				}
			case 2:
				var value int64
				if json.Unmarshal(raw, &value) == nil && value > 0 {
					snapshot.createdAts[topicID] = value
				}
			case 3:
				var object map[string]json.RawMessage
				if json.Unmarshal(raw, &object) == nil && object != nil {
					snapshot.autoMeta[topicID] = append(json.RawMessage(nil), raw...)
				}
			}
		}
	}
	return snapshot, nil
}

func MergeLegacyTopicSnapshot(current map[string]topicstate.Record, legacy LegacyTopicSnapshot, deleted map[string]bool) map[string]topicstate.Record {
	merged := make(map[string]topicstate.Record, len(current)+len(legacy.titles))
	for id, record := range current {
		if !deleted[id] {
			merged[id] = record
		}
	}
	ids := map[string]bool{}
	for id := range legacy.titles {
		ids[id] = true
	}
	for id := range legacy.sources {
		ids[id] = true
	}
	for id := range legacy.createdAts {
		ids[id] = true
	}
	for id := range legacy.autoMeta {
		ids[id] = true
	}
	for id := range ids {
		if deleted[id] {
			delete(merged, id)
			continue
		}
		record := merged[id]
		record.TopicID = id
		legacySource := strings.TrimSpace(legacy.sources[id])
		legacyTitle := strings.TrimSpace(legacy.titles[id])
		if legacyTitle != "" && (legacySource != tabcore.TopicTitleSourceAuto || record.TitleSource != tabcore.TopicTitleSourceManual) {
			record.Title = legacyTitle
		}
		if legacySource != "" && !(legacySource == tabcore.TopicTitleSourceAuto && record.TitleSource == tabcore.TopicTitleSourceManual) {
			record.TitleSource = legacySource
		}
		if createdAt := legacy.createdAts[id]; createdAt > 0 {
			record.CreatedAtMS = createdAt
		}
		if raw := legacy.autoMeta[id]; len(raw) > 0 {
			record.AutoMeta = mergeLegacyAutoMeta(record.AutoMeta, raw)
		}
		merged[id] = record
	}
	return merged
}

func WriteLegacyTopicSnapshot(workspaceRoot string, records map[string]topicstate.Record) ([4]string, error) {
	var digests [4]string
	titles := map[string]string{}
	sources := map[string]string{}
	created := map[string]int64{}
	auto := map[string]json.RawMessage{}
	for id, record := range records {
		if strings.TrimSpace(record.Title) != "" {
			titles[id] = record.Title
		}
		if strings.TrimSpace(record.TitleSource) != "" {
			sources[id] = record.TitleSource
		}
		if record.CreatedAtMS > 0 {
			created[id] = record.CreatedAtMS
		}
		if len(record.AutoMeta) > 0 {
			auto[id] = append(json.RawMessage(nil), record.AutoMeta...)
		}
	}
	values := []any{titles, sources, created, auto}
	for index, path := range LegacyTopicPaths(workspaceRoot) {
		data, err := json.MarshalIndent(values[index], "", "  ")
		if err != nil {
			return digests, err
		}
		if err := ensureLegacyTopicStateDir(workspaceRoot, path); err != nil {
			return digests, err
		}
		if TopicLegacyWriteHookForTest != nil {
			if err := TopicLegacyWriteHookForTest(path); err != nil {
				return digests, err
			}
		}
		if err := fileutil.AtomicWriteFile(path, data, 0o600); err != nil {
			return digests, err
		}
		digests[index] = digestBytes(data)
	}
	return digests, nil
}

func digestBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func legacyDigestsMatch(state topicstate.State, digests [4]string) bool {
	return state.LegacyTitlesDigest == digests[0] &&
		state.LegacySourcesDigest == digests[1] &&
		state.LegacyCreatedAtsDigest == digests[2] &&
		state.LegacyAutoMetaDigest == digests[3]
}

func deletedTopicSet() map[string]bool {
	deleted := callLoadProjectsFile().DeletedTopics
	set := make(map[string]bool, len(deleted))
	for _, topicID := range deleted {
		set[strings.TrimSpace(topicID)] = true
	}
	return set
}

func mergeKnownAutoMeta(existing json.RawMessage, value tabcore.TopicAutoTitleMeta) json.RawMessage {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(existing, &fields)
	known, _ := json.Marshal(value)
	var knownFields map[string]json.RawMessage
	_ = json.Unmarshal(known, &knownFields)
	for _, key := range []string{"stage", "userTurns", "basisHash", "updatedAt"} {
		delete(fields, key)
	}
	maps.Copy(fields, knownFields)
	data, _ := json.Marshal(fields)
	return data
}

func ensureLegacyTopicStateDir(workspaceRoot, path string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(workspaceRoot, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", workspaceRoot)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	if root := strings.TrimSpace(workspaceRoot); root != "" && !tabcore.ExistingDirectory(root) {
		return fmt.Errorf("workspace root %q no longer exists", root)
	}
	return os.MkdirAll(filepath.Dir(path), 0o700)
}

func WriteLegacyStringMap(workspaceRoot, path string, values map[string]string) error {
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := ensureLegacyTopicStateDir(workspaceRoot, path); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, data, 0o600)
}

func WriteLegacyInt64Map(workspaceRoot, path string, values map[string]int64) error {
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := ensureLegacyTopicStateDir(workspaceRoot, path); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, data, 0o600)
}

func WriteLegacyAutoMetaMap(workspaceRoot string, values map[string]tabcore.TopicAutoTitleMeta) error {
	existing, err := loadLegacyRawAutoMetaMap(AutoTitleMetaPath(workspaceRoot))
	if err != nil {
		return err
	}
	rawValues := make(map[string]json.RawMessage, len(values))
	for id, value := range values {
		rawValues[id] = mergeKnownAutoMeta(existing[id], value)
	}
	data, err := json.MarshalIndent(rawValues, "", "  ")
	if err != nil {
		return err
	}
	path := AutoTitleMetaPath(workspaceRoot)
	if err := ensureLegacyTopicStateDir(workspaceRoot, path); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, data, 0o600)
}

func SetLegacyTopicTitle(workspaceRoot, topicID, title, source string) error {
	titles, err := LoadLegacyStringMap(TitlesPath(workspaceRoot))
	if err != nil {
		return err
	}
	sources, err := LoadLegacyStringMap(TitleSourcesPath(workspaceRoot))
	if err != nil {
		return err
	}
	if title == "" {
		delete(titles, topicID)
		delete(sources, topicID)
	} else {
		titles[topicID] = title
		if source == "" {
			delete(sources, topicID)
		} else {
			sources[topicID] = source
		}
	}
	if err := WriteLegacyStringMap(workspaceRoot, TitlesPath(workspaceRoot), titles); err != nil {
		return err
	}
	if err := WriteLegacyStringMap(workspaceRoot, TitleSourcesPath(workspaceRoot), sources); err != nil {
		return err
	}
	if source == tabcore.TopicTitleSourceManual || (source == tabcore.TopicTitleSourceAuto && callIsDefaultTopicTitle(title)) {
		return SetLegacyTopicAutoMeta(workspaceRoot, topicID, nil)
	}
	return nil
}

func SetLegacyTopicCreatedAt(workspaceRoot, topicID string, createdAt int64) error {
	values, err := loadLegacyInt64Map(CreatedAtsPath(workspaceRoot))
	if err != nil {
		return err
	}
	if topicID == "" || createdAt <= 0 {
		delete(values, topicID)
	} else {
		values[topicID] = createdAt
	}
	return WriteLegacyInt64Map(workspaceRoot, CreatedAtsPath(workspaceRoot), values)
}

func SetLegacyTopicAutoMeta(workspaceRoot, topicID string, value *tabcore.TopicAutoTitleMeta) error {
	values, err := loadLegacyRawAutoMetaMap(AutoTitleMetaPath(workspaceRoot))
	if err != nil {
		return err
	}
	if value == nil {
		delete(values, topicID)
	} else {
		values[topicID] = mergeKnownAutoMeta(values[topicID], *value)
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	path := AutoTitleMetaPath(workspaceRoot)
	if err := ensureLegacyTopicStateDir(workspaceRoot, path); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, data, 0o600)
}

func DeleteLegacyTopicState(workspaceRoot, topicID string) error {
	titles, err := LoadLegacyStringMap(TitlesPath(workspaceRoot))
	if err != nil {
		return err
	}
	sources, err := LoadLegacyStringMap(TitleSourcesPath(workspaceRoot))
	if err != nil {
		return err
	}
	created, err := loadLegacyInt64Map(CreatedAtsPath(workspaceRoot))
	if err != nil {
		return err
	}
	auto, err := LoadLegacyAutoMetaMap(AutoTitleMetaPath(workspaceRoot))
	if err != nil {
		return err
	}
	delete(titles, topicID)
	delete(sources, topicID)
	delete(created, topicID)
	delete(auto, topicID)
	if err := WriteLegacyStringMap(workspaceRoot, TitlesPath(workspaceRoot), titles); err != nil {
		return err
	}
	if err := WriteLegacyStringMap(workspaceRoot, TitleSourcesPath(workspaceRoot), sources); err != nil {
		return err
	}
	if err := WriteLegacyInt64Map(workspaceRoot, CreatedAtsPath(workspaceRoot), created); err != nil {
		return err
	}
	return WriteLegacyAutoMetaMap(workspaceRoot, auto)
}

func LoadLegacyStringMap(path string) (map[string]string, error) {
	values := map[string]string{}
	data, err := tabcore.ReadFileUTF8(path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return map[string]string{}, nil
	}
	return values, nil
}

func loadLegacyInt64Map(path string) (map[string]int64, error) {
	values := map[string]int64{}
	data, err := tabcore.ReadFileUTF8(path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return map[string]int64{}, nil
	}
	return values, nil
}

func LoadLegacyAutoMetaMap(path string) (map[string]tabcore.TopicAutoTitleMeta, error) {
	values := map[string]tabcore.TopicAutoTitleMeta{}
	data, err := tabcore.ReadFileUTF8(path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return map[string]tabcore.TopicAutoTitleMeta{}, nil
	}
	return values, nil
}

func loadLegacyRawAutoMetaMap(path string) (map[string]json.RawMessage, error) {
	values := map[string]json.RawMessage{}
	data, err := tabcore.ReadFileUTF8(path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return map[string]json.RawMessage{}, nil
	}
	return values, nil
}

func legacyFallbackAllowed(err error) bool {
	var future *topicstate.FutureSchemaError
	return !errors.As(err, &future)
}

// ScopeOpenedForTest 报告该 root 的 scope 是否已被打开过（tl1093 兼容树守卫的
// 白盒探针：根包测试不可达 mu/scopes 私有面，经此只读面断言「远端虚拟根不得
// 打开本地 topic state」）。测试专用 seam，G 批壳收拢时随垫片面回收（tl2013 登记）。
func (m *TopicStateManager) ScopeOpenedForTest(workspaceRoot string) bool {
	path := config.DesktopTopicStatePath(workspaceRoot)
	key := path
	if key == "" {
		key = "missing:" + workspaceRoot
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.scopes[key] != nil
}
