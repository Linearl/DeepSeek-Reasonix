package session

// session_trash.go — 会话回收站机制族（tl2011 D 批纯移动拆分，源 sessions.go）。
// .trash 常量与路径、DeleteSessionFile、trash 目标校验/准备/唯一目录、live 可丢弃判定、bucket 清点、purge、TrashSessionArtifactsBeforeMove、ReconcileDesktopCleanupPendingLocked。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/store"
)

const SessionTrashDir = ".trash"
const SessionTrashMetaFile = ".trash-meta.json"

func SessionTrashPath(dir string) string { return filepath.Join(dir, SessionTrashDir) }

// DeleteSessionFile moves a session's .jsonl and file sidecars into the local
// trash. Title/display sidecars stay in place so trash previews and restores can
// preserve the user's labels.
func DeleteSessionFile(dir, sessionPath string) error {
	sessionPath, key, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	return TrashSessionArtifacts(dir, sessionPath, key)
}

type TrashedSessionMeta struct {
	Key       string `json:"key"`
	DeletedAt int64  `json:"deletedAt"`
}

func SessionOwnedArtifactPaths(sessionPath string) []string {
	key := filepath.Base(sessionPath)
	artifacts := SessionTrashArtifacts(sessionPath, key)
	paths := make([]string, 0, len(artifacts))
	for _, artifact := range artifacts {
		if strings.TrimSpace(artifact.Src) != "" {
			paths = append(paths, artifact.Src)
		}
	}
	return paths
}

func TrashSessionArtifacts(dir, sessionPath, key string) error {
	return TrashSessionArtifactsBeforeMove(dir, sessionPath, key, nil)
}

func ValidateSessionTrashTarget(dir, sessionPath, key string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(key, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	itemDir := filepath.Join(SessionTrashPath(dir), key)
	if info, err := os.Stat(itemDir); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("session trash target is not a directory: %s", key)
		}
		trashPath := filepath.Join(itemDir, key)
		if trashInfo, err := os.Stat(trashPath); err == nil && !trashInfo.IsDir() {
			removable, err := liveSessionRemovableWithExistingTrash(sessionPath, trashPath)
			if err != nil {
				return err
			}
			if removable {
				return nil
			}
			// tl1367 line 1: probe-path refusals carry the holder identity too —
			// a duplicate trash target blocked by a live holder used to surface
			// the bare sentinel with nothing to act on.
			if busy := sessionLeaseHeldBusyErrorFromProbe(sessionPath); busy != nil {
				return busy
			}
			return nil
		} else if err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

type preparedSessionTrashTarget struct {
	shouldMove     bool
	itemDir        string
	allocateUnique bool
}

func prepareSessionTrashTarget(dir, sessionPath, key string) (preparedSessionTrashTarget, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(key, "..") {
		return preparedSessionTrashTarget{}, fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	if _, err := os.Stat(sessionPath); os.IsNotExist(err) {
		return preparedSessionTrashTarget{}, nil
	} else if err != nil {
		return preparedSessionTrashTarget{}, err
	}
	itemDir := filepath.Join(SessionTrashPath(dir), key)
	if info, err := os.Stat(itemDir); err == nil {
		if !info.IsDir() {
			return preparedSessionTrashTarget{}, fmt.Errorf("session trash target is not a directory: %s", key)
		}
		trashPath := filepath.Join(itemDir, key)
		if trashInfo, err := os.Stat(trashPath); err == nil && !trashInfo.IsDir() {
			removable, err := liveSessionRemovableWithExistingTrash(sessionPath, trashPath)
			if err != nil {
				return preparedSessionTrashTarget{}, err
			}
			if removable {
				return preparedSessionTrashTarget{}, RemoveDesktopSessionArtifacts(sessionPath)
			}
			// tl1367 line 1: identity-carrying refusal, same as the validate pass.
			if busy := sessionLeaseHeldBusyErrorFromProbe(sessionPath); busy != nil {
				return preparedSessionTrashTarget{}, busy
			}
			return preparedSessionTrashTarget{shouldMove: true, allocateUnique: true}, nil
		} else if err != nil && !os.IsNotExist(err) {
			return preparedSessionTrashTarget{}, err
		}
		if err := os.RemoveAll(itemDir); err != nil {
			return preparedSessionTrashTarget{}, err
		}
	} else if !os.IsNotExist(err) {
		return preparedSessionTrashTarget{}, err
	}
	return preparedSessionTrashTarget{shouldMove: true, itemDir: itemDir}, nil
}

func ReserveUniqueSessionTrashItemDir(dir, key string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	root := SessionTrashPath(dir)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	stem := strings.TrimSuffix(key, ".jsonl")
	for i := range 100 {
		name := fmt.Sprintf("%s.jsonl-deleted-%d-%02d", stem, time.Now().UnixNano(), i)
		itemDir := filepath.Join(root, name)
		if err := os.Mkdir(itemDir, 0o755); err == nil {
			return itemDir, nil
		} else if !os.IsExist(err) {
			return "", err
		}
	}
	return "", fmt.Errorf("could not allocate unique trash target for session: %s", key)
}

// liveSessionRemovableWithExistingTrash reports whether a live session file may
// be removed even though a trash copy already exists under the same key: the
// live file must be discardable (empty stub) or byte-identical to the trash
// copy, and no other runtime may hold its session lease — another process could
// be mid-write, and removing the file would silently drop its next save.
func liveSessionRemovableWithExistingTrash(sessionPath, trashPath string) (bool, error) {
	discardable, err := LiveSessionDiscardable(sessionPath)
	if err != nil {
		return false, err
	}
	duplicate := false
	if !discardable {
		duplicate, err = TrashSessionMatchesLive(sessionPath, trashPath)
		if err != nil {
			return false, err
		}
	}
	if !discardable && !duplicate {
		return false, nil
	}
	return !agent.SessionLeaseHeldByOtherRuntime(sessionPath), nil
}

func LiveSessionDiscardable(sessionPath string) (bool, error) {
	if agent.IsCleanupPending(sessionPath) {
		return true, nil
	}
	return LiveSessionContentDiscardable(sessionPath)
}

func LiveSessionContentDiscardable(sessionPath string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	info, err := os.Stat(sessionPath)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if info.IsDir() {
		return false, nil
	}
	if info.Size() == 0 {
		return true, nil
	}
	session, err := agent.LoadSession(sessionPath)
	if err != nil {
		return false, nil
	}
	return !session.HasContent(), nil
}

func TrashSessionMatchesLive(sessionPath, trashPath string) (bool, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(trashPath, "..") {
		return false, fmt.Errorf("invalid path %q: traversal not allowed", trashPath)
	}
	if _, err := os.Stat(sessionPath); err != nil {
		if os.IsNotExist(err) {
			return true, nil
		}
		return false, err
	}
	// Compare decoded transcripts, not .jsonl bytes: the .jsonl file is only
	// a checkpoint cache and can lag the authoritative event log (legacy
	// schema-1 sessions, a save whose non-fatal checkpoint write failed, a
	// crash between the log append and the checkpoint refresh), so two
	// byte-identical checkpoints can hide diverged event logs — and treating
	// them as duplicates would delete the live session's newer history.
	return agent.SessionsShareContent(sessionPath, trashPath)
}

// SessionFileHasConversationContent answers through agent's bounded content
// probe (tl1228): same verdict as the LoadSession+HasContent it replaces, but
// never materializing message bodies. The resolve phase of every session open
// ran a full replay here just for this boolean (measured 3.87s on a big
// session, tl1223); the probe turns it into a byte scan. The error contract
// is unchanged: a failed load reads as no content.
func SessionFileHasConversationContent(sessionPath string) bool {
	// tl2296 path-injection barrier: has-content = keep (conservative).
	if strings.Contains(sessionPath, "..") {
		return true
	}
	if strings.TrimSpace(sessionPath) == "" || agent.IsCleanupPending(sessionPath) {
		return false
	}
	info, err := os.Stat(sessionPath)
	if err != nil || info.IsDir() || info.Size() == 0 {
		return false
	}
	return agent.SessionHasConversationContent(sessionPath)
}

func TrashSessionArtifactsBeforeMove(dir, sessionPath, key string, beforeMove func()) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(sessionPath, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", sessionPath)
	}
	if strings.Contains(key, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", key)
	}
	if err := ValidateSessionTrashTarget(dir, sessionPath, key); err != nil {
		return err
	}
	target, err := prepareSessionTrashTarget(dir, sessionPath, key)
	if err != nil {
		return err
	}
	if !target.shouldMove {
		return agent.ClearCleanupPending(sessionPath)
	}
	// Acquired after prepareSessionTrashTarget: the duplicate-trash path in
	// there takes its own removal guard, and the guard is not reentrant.
	guard, err := AcquireSessionRemovalGuardForOp("session_trash_move", sessionPath)
	if err != nil {
		return err
	}
	defer guard.Release()
	if err := callTopicDirMarkerInvalidator(dir); err != nil {
		return err
	}
	itemDir := target.itemDir
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if target.allocateUnique {
		itemDir, err = ReserveUniqueSessionTrashItemDir(dir, key)
		if err != nil {
			return err
		}
	} else if err := os.MkdirAll(itemDir, 0o755); err != nil {
		return err
	}
	if beforeMove != nil {
		beforeMove()
	}
	// tl1442-ext: the full store inventory moves counted, the stem-prefix
	// sweep guarantees zero residue for shapes the inventory does not list,
	// and the deletion log carries the same counting keys as every other
	// deletion chain.
	report, err := MoveSessionTrashArtifactsToBucket(dir, sessionPath, key, itemDir)
	if err != nil {
		return err
	}
	if err := guard.RemoveSidecarsAndRelease(); err != nil {
		return err
	}
	meta := TrashedSessionMeta{Key: key, DeletedAt: time.Now().UnixMilli()}
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(itemDir, SessionTrashMetaFile), b, 0o644); err != nil {
		return err
	}
	if err := agent.ClearCleanupPending(sessionPath); err != nil {
		return err
	}
	LogSessionTrashMove(dir, key, &report)
	return nil
}

// TrashedBucketRecord is one listing-valid trash bucket with its trash-meta
// fields folded in (tl1474). The old chain read `.trash-meta.json` twice per
// record — once for the key inside the listing walk, once more via
// TrashedSessionDeletedAt during assembly — and on the reporting machine each
// of those tiny reads cost ~10ms cold. One read now feeds both.
type TrashedBucketRecord struct {
	Path      string // validated transcript path inside the bucket
	DeletedAt int64  // from the same meta bytes the key came from; 0 when absent/unparseable
}

// ListTrashedSessionBuckets is the folded form of ListTrashedSessionFiles:
// identical bucket walk, identical key selection, identical validation — with
// deletedAt captured from the same meta read instead of a second file read
// per record. Restore/purge/clear keep consuming ListTrashedSessionFiles.
func ListTrashedSessionBuckets(dir string) ([]TrashedBucketRecord, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	root := SessionTrashPath(dir)
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(root, "..") {
		return nil, fmt.Errorf("invalid path %q: traversal not allowed", root)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrashedBucketRecord{}, nil
		}
		return nil, err
	}
	records := []TrashedBucketRecord{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		itemDir := filepath.Join(root, e.Name())
		keys := []string{}
		deletedAt := int64(0)
		if b, err := tabcore.ReadFileUTF8(filepath.Join(itemDir, SessionTrashMetaFile)); err == nil {
			var meta TrashedSessionMeta
			if json.Unmarshal(b, &meta) == nil {
				// Same bytes, same decode: deletedAt rides the key read
				// (TrashedSessionDeletedAt's semantics — unparseable/missing
				// meta yields 0 — preserved).
				deletedAt = meta.DeletedAt
				if store.IsSessionTranscriptName(meta.Key) {
					keys = append(keys, meta.Key)
				}
			}
		}
		if store.IsSessionTranscriptName(e.Name()) {
			keys = append(keys, e.Name())
		}
		if len(keys) == 0 {
			// tl1429b: a meta-less unique bucket (crash between the artifact
			// move and the meta write) used to vanish from this listing while
			// its bytes sat in the trash forever. Offer its transcript-named
			// entries and ValidateTrashedSessionPath's meta-less fallback
			// accepts the pair, keeping the record visible AND clearable.
			// tl1449: 从「恰 1」放宽为「取第一个」——多 transcript 桶此前整桶
			// 静默漏列。桶是还原/清除的单桶语义,一条记录足以代表整桶。
			inner, _ := os.ReadDir(itemDir)
			named := []string{}
			for _, fe := range inner {
				if !fe.IsDir() && store.IsSessionTranscriptName(fe.Name()) {
					named = append(named, fe.Name())
				}
			}
			if len(named) > 0 {
				keys = append(keys, named[0])
			}
		}
		// tl1449: 每桶至多出一条;transcript 已消失的空壳桶(meta 在、内容没了,
		// restore/purge 半途失败的中间态)此前因 os.Stat 失败被静默跳过——不可
		// 见即不可清,清空后永远躺在磁盘上(症状②③的磁盘残留面)。结构性有效
		// (validate 放行)即出记录;transcript 的存在与否不再决定列与不列。
		for _, key := range keys {
			path := filepath.Join(itemDir, key)
			validPath, _, _, err := ValidateTrashedSessionPath(dir, path)
			if err != nil {
				continue
			}
			// tl2296 path-injection barrier: guard the exact sink-reaching variable.
			if strings.Contains(validPath, "..") {
				continue
			}
			info, statErr := os.Stat(validPath)
			if statErr != nil && !os.IsNotExist(statErr) {
				continue
			}
			if statErr == nil && info.IsDir() {
				continue
			}
			records = append(records, TrashedBucketRecord{Path: validPath, DeletedAt: deletedAt})
			break
		}
	}
	return records, nil
}

func ListTrashedSessionFiles(dir string) ([]string, error) {
	records, err := ListTrashedSessionBuckets(dir)
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(records))
	for i, record := range records {
		paths[i] = record.Path
	}
	return paths, nil
}

func TrashedSessionDeletedAt(path string) int64 {
	b, err := tabcore.ReadFileUTF8(filepath.Join(filepath.Dir(path), SessionTrashMetaFile))
	if err != nil {
		return 0
	}
	var meta TrashedSessionMeta
	if err := json.Unmarshal(b, &meta); err != nil {
		return 0
	}
	return meta.DeletedAt
}

func PurgeTrashedSessionFile(dir, path string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(path, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", path)
	}
	_, key, itemDir, err := ValidateTrashedSessionPath(dir, path)
	if err != nil {
		return err
	}
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	if err := os.RemoveAll(itemDir); err != nil {
		return err
	}
	if err := UpdateSessionTitles(dir, func(m map[string]string) bool {
		if _, ok := m[key]; !ok {
			return false
		}
		delete(m, key)
		return true
	}); err != nil {
		return err
	}
	if err := removeSessionDisplayKey(dir, key); err != nil {
		return err
	}
	if err := RemoveSessionPlannerDisplay(dir, key); err != nil {
		return err
	}
	return nil
}

// ReconcileDesktopCleanupPendingLocked 迁移自根留根件（tl2011 S2 追加段：其 trash 兄弟
// 已随包，App 状态触点为零，包内直落）。Caller holds a.sessionRemovalMu（锁获取点仍在
// main 侧 App 方法，评估报告 §6-2 铁律不变）。
// reconcileDesktopCleanupPendingLocked runs the cleanup-pending reconcile for
// one session dir. Caller holds a.sessionRemovalMu (the restore preflight
// calls this variant from inside its own held mutex).
func ReconcileDesktopCleanupPendingLocked(dir string) error {
	return agent.ReconcileCleanupPending(dir, func(item agent.CleanupPendingInfo) error {
		if strings.TrimSpace(item.Meta.Operation) == "delete" {
			sessionPath, key, err := ValidateSessionPath(dir, item.SessionPath)
			if err != nil {
				return err
			}
			return ReconcileDesktopTrashSessionArtifacts(dir, sessionPath, key)
		}
		return RemoveDesktopSessionArtifacts(item.SessionPath)
	})
}
