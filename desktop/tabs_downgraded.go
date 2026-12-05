package main

// tabs_downgraded.go — tl2010e 降级函数收容（拍板① 纯类型包形态）。
// 原 WorkspaceTab/tabEventSink 域方法降级为普通函数（receiver 显式参数化），
// 域调用保持 main 直调；方法收口延 G 批。tabcore 类型经 tabcore.* 引用。

import (
	"sync"

	"reasonix/desktop/internal/desktop/tabcore"
)

// ---- session_lease_handoff.go recv methods ----
// handoffSessionLease acquires path and publishes it on the tab without
// releasing the previous lease. Recovery callbacks use the returned lease to
// retire the old path only after the current authority-guarded save returns.
func tabHandoffSessionLease(*tabcore.WorkspaceTab, path string) (*agent.SessionLease, error) {
	if t == nil || t.ReadOnly {
		return nil, nil
	}
	key := sessionRuntimeKey(path)
	if key == "" {
		return nil, nil
	}
	t.sessionLeaseMu.Lock()
	if t.sessionLease != nil && sessionRuntimeKey(t.sessionLease.Path()) == key {
		t.storeSessionLeaseRuntimeKey(key)
		t.sessionLeaseMu.Unlock()
		return nil, nil
	}
	lease, err := agent.TryAcquireSessionLease(key)
	if err != nil {
		t.sessionLeaseMu.Unlock()
		return nil, err
	}
	if hook := sessionLeaseAcquireHookForTest; hook != nil {
		hook()
	}
	old := t.sessionLease
	t.sessionLease = lease
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	tabStartTakeoverRequestWatcher(t, key)
	return old, nil
}

func tabSwapSessionLease(*tabcore.WorkspaceTab, lease *agent.SessionLease) *agent.SessionLease {
	if t == nil {
		return lease
	}
	t.sessionLeaseMu.Lock()
	old := t.sessionLease
	t.sessionLease = lease
	key := ""
	if lease != nil {
		key = sessionRuntimeKey(lease.Path())
	}
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	if lease != nil {
		tabStartTakeoverRequestWatcher(t, key)
	} else {
		tabStopTakeoverRequestWatcher(t)
	}
	return old
}

// startTakeoverRequestWatcher polls for a remote takeover request marker
// (<session>.takeover-request, written by the serve takeover endpoint) while
// this tab holds the session lease. When a request arrives the tab prompts;
// on accept (or headless) the tab ENTERS THE YIELDING STATE (539 route A):
// the lease is kept, the running turn finishes, then the lease is released
// with a handoff reservation and the marker flips to the yielded ack. The
// tab never cancels the turn here — only a forced request does (T3).
func tabStartTakeoverRequestWatcher(*tabcore.WorkspaceTab, path string) {
	if t == nil || t.takeoverWatchStop != nil {
		return
	}
	stop := make(chan struct{})
	t.takeoverWatchStop = stop
	go func() {
		marker := path[:len(path)-len(".jsonl")] + ".takeover-request"
		slog.Info("desktop: takeover watcher started", "path", path, "marker", marker)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if _, err := os.Stat(marker); err != nil {
					continue
				}
				raw, rerr := os.ReadFile(marker)
				if rerr != nil {
					continue
				}
				state := agent.ParseTakeoverMarker(string(raw))
				switch state.Kind {
				case agent.TakeoverMarkerKindForced:
					// Remote forced takeover (GC's double-gated button) in the
					// direct-serve topology: no desktop prompt — cancel and
					// yield (T3). The machine cancels the running turn.
					slog.Info("desktop: forced takeover request detected, yielding without prompt", "marker", marker)
					beginSessionYieldToTakeover(t, path, marker, true)
					return
				case agent.TakeoverMarkerKindPending, agent.TakeoverMarkerKindYielded:
					// A takeover already in flight (the gateway gate accepted
					// it, or this very tab's yield machine published the ack):
					// never double-prompt.
					continue
				case agent.TakeoverMarkerKindRequest:
					if sessionYieldActiveForTab(t) {
						// Our own yield machine is about to rewrite this
						// marker to pending; don't race it with a prompt.
						continue
					}
				default:
					continue
				}
				from := state.TargetWriterID
				takeoverBridgeMu.Lock()
				sink := takeoverPromptSink
				takeoverBridgeMu.Unlock()
				if sink == nil {
					// Headless: no prompt, but the yield still honors the
					// running turn (539: headless skips the dialog, not the
					// wait).
					slog.Info("desktop: takeover request detected, yielding (no prompt sink)", "marker", marker)
					beginSessionYieldToTakeover(t, path, marker, false)
					return
				}
				slog.Info("desktop: takeover request detected, prompting user", "marker", marker, "from", from)
				reply := registerTakeoverPending(marker)
				sink(takeoverDecisionReq{Marker: marker, Path: path, From: from, Reply: reply})
				promptTimeout := takeoverPromptTimeoutForTest
				select {
				case accept := <-reply:
					unregisterTakeoverPending(marker)
					if !accept {
						slog.Info("desktop: takeover request rejected by user", "marker", marker)
						_ = os.Remove(marker)
						continue // tab keeps its lease; keep watching
					}
					beginSessionYieldToTakeover(t, path, marker, false)
					return
				case <-time.After(promptTimeout):
					// Serve's takeover poll waits T2 for a PENDING yield; a
					// never-answered prompt must resolve as a refusal so the
					// remote side is not strung along.
					unregisterTakeoverPending(marker)
					slog.Info("desktop: takeover prompt timed out, refusing", "marker", marker)
					_ = os.Remove(marker)
				case <-stop:
					unregisterTakeoverPending(marker)
					return
				}
			}
		}
	}()
}

func tabStopTakeoverRequestWatcher(*tabcore.WorkspaceTab) {
	if t == nil || t.takeoverWatchStop == nil {
		return
	}
	select {
	case <-t.takeoverWatchStop:
	default:
		close(t.takeoverWatchStop)
	}
	t.takeoverWatchStop = nil
}

// releaseSessionLeaseQuietly drops this tab's lease without touching
// persisted ReadOnly and without detaching the tab's terminal.
func tabRetainLegacyPinnedFiles(*tabcore.WorkspaceTab, files []string) {
	normalized, err := normalizePinnedContextFiles(files)
	if err != nil {
		normalized = []string{}
	}
	t.setPinnedFilesState(normalized, files)
}

// PinFile updates the tab-local cache. Durable desktop mutations go through
// PinFileForTab so the session sidecar and controller change atomically.
func tabPinFile(*tabcore.WorkspaceTab, relPath string) (PinnedFileInfo, error) {
	if t == nil {
		return PinnedFileInfo{}, errors.New("tab is nil")
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	files := t.GetPinnedFiles()
	if slices.Contains(files, clean) {
		build := buildPinnedContext(t.WorkspaceRoot, files)
		info, _ := pinnedInfoForPath(build.Infos, clean)
		return info, nil
	}
	if len(files) >= maxPinnedFileCount {
		return PinnedFileInfo{}, fmt.Errorf("at most %d files can be pinned", maxPinnedFileCount)
	}
	candidate := append(files, clean)
	candidate, err = normalizePinnedContextFiles(candidate)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	build := buildPinnedContext(t.WorkspaceRoot, candidate)
	info, ok := pinnedInfoForPath(build.Infos, clean)
	if !ok {
		return PinnedFileInfo{}, errors.New("pinned file could not be inspected")
	}
	if info.Error != "" {
		return PinnedFileInfo{}, errors.New(info.Error)
	}
	t.setPinnedFiles(candidate)
	return info, nil
}

func tabUnpinFile(*tabcore.WorkspaceTab, relPath string) error {
	if t == nil {
		return errors.New("tab is nil")
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return err
	}
	files := t.GetPinnedFiles()
	next := make([]string, 0, len(files))
	for _, path := range files {
		if path != clean {
			next = append(next, path)
		}
	}
	t.setPinnedFiles(next)
	return nil
}

func tabGetPinnedFilesInfo(*tabcore.WorkspaceTab) []PinnedFileInfo {
	if t == nil {
		return []PinnedFileInfo{}
	}
	return buildPinnedContext(t.WorkspaceRoot, t.GetPinnedFiles()).Infos
}

func tabRecordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent string, messages []HistoryMessage) error {
	if strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(userContent) == "" || len(messages) == 0 {
		return nil
	}
	key := filepath.Base(sessionPath)
	turn := plannerDisplayTurn{
		TurnID:   strings.TrimSpace(turnID),
		UserHash: messageDisplayKey(userContent),
		Messages: cloneHistoryMessages(messages),
	}
	return updateSessionPlannerDisplays(dir, false, func(m sessionPlannerDisplayMap) bool {
		if turn.TurnID != "" {
			for i := range m[key] {
				if m[key][i].TurnID == turn.TurnID {
					m[key][i] = turn
					return true
				}
			}
		}
		m[key] = append(m[key], turn)
		return true
	})
}

// turnTraceSession 是一个会话的累计面：按 turnId 归并、按到达序成环
// （bounded window），快照幂等（不 drain——额外一次快照不丢记录）。
// workspaceGitBranchForMeta is the cached variant used by high-frequency UI
// metadata refreshes. It never waits for git on the caller path: stale branch
// metadata is less harmful than blocking tab activation or hydration. Workflows
// that need an immediate git read, such as WorkspaceChanges, should call
// workspaceGitBranch directly.
func tabWorkspaceGitBranchForMeta(base string) string {
	key := filepath.Clean(base)
	now := time.Now()

	workspaceGitBranchCache.Lock()
	if cached, ok := workspaceGitBranchCache.entries[key]; ok {
		branch := cached.branch
		if now.Before(cached.expires) || cached.refreshing {
			workspaceGitBranchCache.Unlock()
			return branch
		}
		cached.refreshing = true
		workspaceGitBranchCache.entries[key] = cached
		workspaceGitBranchCache.Unlock()
		go refreshWorkspaceGitBranchForMeta(key, base)
		return branch
	}

	workspaceGitBranchCache.entries[key] = workspaceGitBranchCacheEntry{
		expires:    now.Add(workspaceGitBranchCacheTTL),
		refreshing: true,
	}
	workspaceGitBranchCache.Unlock()

	go refreshWorkspaceGitBranchForMeta(key, base)
	return ""
}


// ---- tl2010e 降级：TabMeta enrich（依赖 main git branch 缓存域）----

func enrichTabMeta(meta TabMeta) TabMeta {
	if meta.Active {
		meta.GitBranch = workspaceGitBranchForMeta(meta.WorkspaceRoot)
	}
	return meta
}

func enrichTabMetas(metas []TabMeta) []TabMeta {
	for i := range metas {
		if metas[i].Active {
			metas[i].GitBranch = workspaceGitBranchForMeta(metas[i].WorkspaceRoot)
		}
	}
	return metas
}
