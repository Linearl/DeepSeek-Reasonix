package bot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestGatewaySessionOptionsUseConnectionToolApprovalOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		Model:            "default-model",
		ToolApprovalMode: "auto",
		Channels: map[Platform]ChannelConfig{
			PlatformFeishu: {Model: "platform-model", ToolApprovalMode: "ask"},
		},
		ConnectionChannels: map[string]ChannelConfig{
			"feishu-lark": {Model: "lark-model", ToolApprovalMode: "yolo"},
		},
	}, nil, logger)

	model, _, mode := gw.sessionOptionsForMessage(InboundMessage{
		Platform:     PlatformFeishu,
		ConnectionID: "feishu-lark",
	})
	if model != "lark-model" || mode != "yolo" {
		t.Fatalf("lark session options = model %q mode %q, want lark-model/yolo", model, mode)
	}

	model, _, mode = gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformFeishu})
	if model != "platform-model" || mode != "ask" {
		t.Fatalf("platform session options = model %q mode %q, want platform-model/ask", model, mode)
	}
}

func TestGatewayNewSessionRemembersRotatedSessionPath(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var remembered string
	gw := NewGateway(GatewayConfig{
		OnSessionReady: func(msg InboundMessage, sessionID string) error {
			remembered = sessionID
			return nil
		},
	}, nil, logger)
	adapter := newFakeAdapter(PlatformWeixin, "fake-weixin")
	msg := InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-weixin",
		Domain:       "weixin",
		ChatType:     ChatDM,
		ChatID:       "chat",
		UserID:       "user",
		Text:         "/new",
	}
	key := BuildSessionKey(msg.Session())
	sessionDir := t.TempDir()
	oldPath := agent.NewSessionPath(sessionDir, "old-model")
	exec := agent.New(gatewayFakeProvider{}, tool.NewRegistry(), agent.NewSession("system"), agent.Options{}, event.Discard)
	ctrl := control.New(control.Options{Executor: exec, SessionDir: sessionDir, SessionPath: oldPath, Label: "fake-model"})
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(oldPath); err != nil {
		t.Fatalf("bind old session lease: %v", err)
	}
	gw.controllers[key] = &sessionState{ctrl: ctrl, leases: leases, sessionPath: oldPath}

	gw.handleSlashCommand(context.Background(), adapter, key, msg)

	if remembered == "" || !strings.HasPrefix(remembered, "path:") {
		t.Fatalf("remembered session = %q, want path target", remembered)
	}
	if remembered == "path:"+oldPath {
		t.Fatalf("remembered session = %q, want rotated path", remembered)
	}
	if ctrl.SessionPath() == oldPath {
		t.Fatalf("controller session path was not rotated")
	}
	if got := leases.HeldPath(); got != agent.CanonicalSessionPath(ctrl.SessionPath()) {
		t.Fatalf("held lease = %q, want rotated path %q", got, agent.CanonicalSessionPath(ctrl.SessionPath()))
	}
	oldLease, err := agent.TryAcquireSessionLease(oldPath)
	if err != nil {
		t.Fatalf("old session lease was not released: %v", err)
	}
	oldLease.Release()
	gw.closeSessions()
}

func TestGatewayRecoveryRebindsLeaseAndRemembersSessionPath(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := schemaOneTempDir(t)
	originalPath := filepath.Join(dir, "session.jsonl")

	disk := agent.NewSession("sys")
	disk.Add(provider.Message{Role: provider.RoleUser, Content: "first"})
	disk.Add(provider.Message{Role: provider.RoleAssistant, Content: "disk"})
	if err := disk.Save(originalPath); err != nil {
		t.Fatalf("save disk session: %v", err)
	}

	local := agent.NewSession("sys")
	local.Add(provider.Message{Role: provider.RoleUser, Content: "first"})
	local.Add(provider.Message{Role: provider.RoleAssistant, Content: "local"})
	exec := agent.New(nil, nil, local, agent.Options{}, event.Discard)

	var remembered []string
	gw := NewGateway(GatewayConfig{
		OnSessionReady: func(_ InboundMessage, sessionID string) error {
			remembered = append(remembered, sessionID)
			return nil
		},
	}, nil, logger)
	msg := InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-main",
		Domain:       "weixin",
		ChatType:     ChatDM,
		ChatID:       "chat",
		UserID:       "user",
	}
	key := BuildSessionKey(msg.Session())
	adapter := newFakeAdapter(PlatformWeixin, "fake-weixin")
	sessionSink := &sessionEventSink{}
	sessionSink.setTarget(newRenderSink(
		context.Background(), adapter, msg.ConnectionID, msg.Domain, msg.ChatID,
		msg.ChatType, msg.UserID, msg.MessageID, logger, nil, nil,
	))
	t.Cleanup(func() { sessionSink.setTarget(nil) })
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(originalPath); err != nil {
		t.Fatalf("bind original session lease: %v", err)
	}
	state := &sessionState{sink: sessionSink, leases: leases, sessionPath: originalPath}
	gw.controllers[key] = state
	gw.sessionOverrides[key] = sessionRuntimeOverride{sessionPath: originalPath, label: "session:original"}
	ctrl := control.New(control.Options{
		Executor:           exec,
		SessionDir:         dir,
		SessionPath:        originalPath,
		Label:              "test",
		Sink:               sessionSink,
		OnSessionRecovered: gw.botSessionRecoveredHandler(key, msg, state),
	})
	state.ctrl = ctrl
	mustBindBotControllerAuthority(t, leases, ctrl)
	t.Cleanup(gw.closeSessions)

	if err := ctrl.Snapshot(); err != nil {
		t.Fatalf("snapshot diverged session: %v", err)
	}
	recoveryPath := ctrl.SessionPath()
	if recoveryPath == "" || recoveryPath == originalPath {
		t.Fatalf("controller path = %q, want recovery path", recoveryPath)
	}
	if got := leases.HeldPath(); got != agent.CanonicalSessionPath(recoveryPath) {
		t.Fatalf("held lease = %q, want recovery path %q", got, agent.CanonicalSessionPath(recoveryPath))
	}
	leases.WaitForRetiredLeases()
	mustAcquireAndReleaseBotSessionLease(t, originalPath)

	gw.mu.Lock()
	gotStatePath := state.sessionPath
	gotOverridePath := gw.sessionOverrides[key].sessionPath
	gw.mu.Unlock()
	if canonicalBotPath(gotStatePath) != canonicalBotPath(recoveryPath) {
		t.Fatalf("state path = %q, want recovery path %q", gotStatePath, recoveryPath)
	}
	if canonicalBotPath(gotOverridePath) != canonicalBotPath(recoveryPath) {
		t.Fatalf("override path = %q, want recovery path %q", gotOverridePath, recoveryPath)
	}
	if len(remembered) != 1 || remembered[0] != botSessionTarget(recoveryPath) {
		t.Fatalf("remembered sessions = %v, want [%q]", remembered, botSessionTarget(recoveryPath))
	}

	if err := ctrl.Snapshot(); err != nil {
		t.Fatalf("snapshot recovered session: %v", err)
	}
	matches, err := filepath.Glob(filepath.Join(dir, "*-recovery-*.jsonl"))
	if err != nil {
		t.Fatalf("glob recovery sessions: %v", err)
	}
	transcripts := matches[:0]
	for _, path := range matches {
		if !strings.HasSuffix(path, ".events.jsonl") && !strings.HasSuffix(path, ".conflicts.jsonl") && !strings.HasSuffix(path, ".turns.jsonl") {
			transcripts = append(transcripts, path)
		}
	}
	if len(transcripts) != 1 || transcripts[0] != recoveryPath {
		t.Fatalf("recovery transcripts = %v, want only %q", transcripts, recoveryPath)
	}
	if sent := adapter.sentMessages(); len(sent) != 0 {
		t.Fatalf("recovery maintenance leaked into IM messages: %+v", sent)
	}
}

func TestGatewayRecoveryLeaseFailureKeepsOriginalGeneration(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	originalPath := filepath.Join(dir, "original.jsonl")
	recoveryPath := filepath.Join(dir, "recovery.jsonl")
	readyCalls := 0
	gw := NewGateway(GatewayConfig{
		OnSessionReady: func(InboundMessage, string) error {
			readyCalls++
			return nil
		},
	}, nil, logger)
	msg := InboundMessage{Platform: PlatformWeixin, ChatType: ChatDM, ChatID: "chat", UserID: "user"}
	key := BuildSessionKey(msg.Session())
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(originalPath); err != nil {
		t.Fatalf("bind original session lease: %v", err)
	}
	defer leases.Release()
	blocker, err := agent.TryAcquireSessionLease(recoveryPath)
	if err != nil {
		t.Fatalf("bind recovery blocker: %v", err)
	}
	defer blocker.Release()
	state := &sessionState{leases: leases, sessionPath: originalPath}
	gw.controllers[key] = state
	gw.sessionOverrides[key] = sessionRuntimeOverride{sessionPath: originalPath}

	err = gw.botSessionRecoveredHandler(key, msg, state)(control.SessionRecoveryInfo{
		OriginalPath: originalPath,
		RecoveryPath: recoveryPath,
	})
	if err == nil {
		t.Fatal("recovery handoff succeeded while recovery lease was held")
	}
	if got := leases.HeldPath(); got != agent.CanonicalSessionPath(originalPath) {
		t.Fatalf("held lease = %q, want original path %q", got, agent.CanonicalSessionPath(originalPath))
	}
	gw.mu.Lock()
	gotStatePath := state.sessionPath
	gotOverridePath := gw.sessionOverrides[key].sessionPath
	gw.mu.Unlock()
	if gotStatePath != originalPath || gotOverridePath != originalPath {
		t.Fatalf("paths changed after failed handoff: state=%q override=%q", gotStatePath, gotOverridePath)
	}
	if readyCalls != 0 {
		t.Fatalf("session-ready callback ran %d times after failed handoff", readyCalls)
	}
}

func TestGatewayLateRecoveryCannotReplaceCurrentSessionMapping(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.jsonl")
	oldRecoveryPath := filepath.Join(dir, "old-recovery.jsonl")
	currentPath := filepath.Join(dir, "current.jsonl")
	readyCalls := 0
	gw := NewGateway(GatewayConfig{
		OnSessionReady: func(InboundMessage, string) error {
			readyCalls++
			return nil
		},
	}, nil, logger)
	msg := InboundMessage{Platform: PlatformWeixin, ChatType: ChatDM, ChatID: "chat", UserID: "user"}
	key := BuildSessionKey(msg.Session())
	oldLeases := control.NewSessionLeaseKeeper()
	if err := oldLeases.Rebind(oldPath); err != nil {
		t.Fatalf("bind old session lease: %v", err)
	}
	defer oldLeases.Release()
	oldState := &sessionState{leases: oldLeases, sessionPath: oldPath}
	currentState := &sessionState{sessionPath: currentPath}
	gw.controllers[key] = currentState
	gw.sessionOverrides[key] = sessionRuntimeOverride{sessionPath: currentPath}

	if err := gw.botSessionRecoveredHandler(key, msg, oldState)(control.SessionRecoveryInfo{
		OriginalPath: oldPath,
		RecoveryPath: oldRecoveryPath,
	}); err != nil {
		t.Fatalf("late recovery handoff: %v", err)
	}
	if got := oldLeases.HeldPath(); got != agent.CanonicalSessionPath(oldRecoveryPath) {
		t.Fatalf("old generation lease = %q, want recovery path %q", got, agent.CanonicalSessionPath(oldRecoveryPath))
	}
	gw.mu.Lock()
	gotCurrentPath := currentState.sessionPath
	gotOverridePath := gw.sessionOverrides[key].sessionPath
	gw.mu.Unlock()
	if gotCurrentPath != currentPath || gotOverridePath != currentPath {
		t.Fatalf("current mapping overwritten by late recovery: state=%q override=%q", gotCurrentPath, gotOverridePath)
	}
	if readyCalls != 0 {
		t.Fatalf("session-ready callback ran %d times for retired generation", readyCalls)
	}
}

func TestGatewayLateRecoveryAfterRetirementDoesNotReacquireLease(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dir := t.TempDir()
	originalPath := filepath.Join(dir, "original.jsonl")
	recoveryPath := filepath.Join(dir, "recovery.jsonl")
	gw := NewGateway(GatewayConfig{}, nil, logger)
	msg := InboundMessage{Platform: PlatformWeixin, ChatType: ChatDM, ChatID: "chat", UserID: "user"}
	key := BuildSessionKey(msg.Session())
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(originalPath); err != nil {
		t.Fatalf("bind original session lease: %v", err)
	}
	state := &sessionState{leases: leases, sessionPath: originalPath}
	gw.controllers[key] = state
	handler := gw.botSessionRecoveredHandler(key, msg, state)

	// Gateway shutdown retires and releases the state before waiting for every
	// turn goroutine. A callback already captured by the controller must not
	// reacquire a lease after that teardown.
	gw.closeSessions()
	if got := leases.HeldPath(); got != "" {
		t.Fatalf("lease after retirement = %q, want empty", got)
	}
	if err := handler(control.SessionRecoveryInfo{
		OriginalPath: originalPath,
		RecoveryPath: recoveryPath,
	}); !errors.Is(err, errBotSessionRetired) {
		t.Fatalf("late recovery error = %v, want %v", err, errBotSessionRetired)
	}
	if got := leases.HeldPath(); got != "" {
		t.Fatalf("late recovery reacquired lease after retirement: %q", got)
	}
	probe, err := agent.TryAcquireSessionLease(recoveryPath)
	if err != nil {
		t.Fatalf("recovery lease remained unavailable after late callback: %v", err)
	}
	probe.Release()
}

func TestGatewayNewSessionLeaseFailureRetiresSession(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	readyCalls := 0
	gw := NewGateway(GatewayConfig{
		OnSessionReady: func(InboundMessage, string) error {
			readyCalls++
			return nil
		},
	}, nil, logger)
	adapter := newFakeAdapter(PlatformWeixin, "fake-weixin")
	msg := InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-weixin",
		Domain:       "weixin",
		ChatType:     ChatDM,
		ChatID:       "chat",
		UserID:       "user",
		Text:         "/new",
	}
	key := BuildSessionKey(msg.Session())
	sessionDir := t.TempDir()
	oldPath := filepath.Join(sessionDir, "old.jsonl")
	newPath := filepath.Join(sessionDir, "new.jsonl")
	ctrl := &rotatingBotController{path: oldPath, newPath: newPath}
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(oldPath); err != nil {
		t.Fatalf("bind old session lease: %v", err)
	}
	blocker, err := agent.TryAcquireSessionLease(newPath)
	if err != nil {
		t.Fatalf("hold rotated session lease: %v", err)
	}
	defer blocker.Release()
	gw.controllers[key] = &sessionState{ctrl: ctrl, leases: leases, sessionPath: oldPath}

	gw.handleSlashCommand(context.Background(), adapter, key, msg)

	gw.mu.Lock()
	_, exists := gw.controllers[key]
	gw.mu.Unlock()
	if exists {
		t.Fatal("lease-failed session remains registered")
	}
	if ctrl.newCalls != 1 || !ctrl.closed {
		t.Fatalf("controller lifecycle = new calls %d closed %v, want 1/true", ctrl.newCalls, ctrl.closed)
	}
	if got := leases.HeldPath(); got != "" {
		t.Fatalf("old lease remained held after retirement: %q", got)
	}
	oldLease, err := agent.TryAcquireSessionLease(oldPath)
	if err != nil {
		t.Fatalf("old session lease was not released after retirement: %v", err)
	}
	oldLease.Release()
	if readyCalls != 0 {
		t.Fatalf("session-ready callback ran %d times after failed creation", readyCalls)
	}
	sent := adapter.sentMessages()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "新会话创建失败") || strings.Contains(sent[0].Text, "已开始新会话") {
		t.Fatalf("sent messages = %+v, want a single creation-failed response", sent)
	}
}

func TestGatewayCloseSessionStateReleasesSessionLease(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{}, nil, logger)
	path := filepath.Join(t.TempDir(), "session.jsonl")
	leases := control.NewSessionLeaseKeeper()
	if err := leases.Rebind(path); err != nil {
		t.Fatalf("bind session lease: %v", err)
	}
	ctrl := control.New(control.Options{})

	gw.closeSessionState(&sessionState{ctrl: ctrl, leases: leases})

	lease, err := agent.TryAcquireSessionLease(path)
	if err != nil {
		t.Fatalf("session lease was not released after controller close: %v", err)
	}
	lease.Release()
}

func TestGatewaySessionOptionsUseChannelOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		Model:         "global-model",
		WorkspaceRoot: "/global",
		Channels: map[Platform]ChannelConfig{
			PlatformFeishu: {Model: "feishu-model", WorkspaceRoot: "/feishu"},
			PlatformWeixin: {WorkspaceRoot: "/weixin"},
		},
	}, nil, logger)

	model, root, mode := gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformFeishu})
	if model != "feishu-model" || root != "/feishu" {
		t.Fatalf("feishu options = %q,%q; want channel override", model, root)
	}
	if mode != "ask" {
		t.Fatalf("feishu tool approval mode = %q, want ask", mode)
	}

	model, root, mode = gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformWeixin})
	if model != "global-model" || root != "/weixin" {
		t.Fatalf("weixin options = %q,%q; want global model and channel root", model, root)
	}
	if mode != "ask" {
		t.Fatalf("weixin tool approval mode = %q, want ask", mode)
	}

	model, root, mode = gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformQQ})
	if model != "global-model" || root != "/global" {
		t.Fatalf("qq options = %q,%q; want global defaults", model, root)
	}
	if mode != "ask" {
		t.Fatalf("qq tool approval mode = %q, want ask", mode)
	}
}

func TestGatewaySessionOptionsPreferConnectionOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		Model:         "global-model",
		WorkspaceRoot: "/global",
		Channels: map[Platform]ChannelConfig{
			PlatformFeishu: {Model: "feishu-model", WorkspaceRoot: "/feishu"},
		},
		ConnectionChannels: map[string]ChannelConfig{
			"feishu-lark": {Model: "lark-model", WorkspaceRoot: "/lark"},
		},
	}, nil, logger)

	model, root, mode := gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformFeishu, ConnectionID: "feishu-lark"})
	if model != "lark-model" || root != "/lark" {
		t.Fatalf("lark options = %q,%q; want connection override", model, root)
	}
	if mode != "ask" {
		t.Fatalf("lark tool approval mode = %q, want ask", mode)
	}
}

func TestGatewaySessionOptionsPreferConnectionSessionMappingWorkspace(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		Model:         "global-model",
		WorkspaceRoot: "/global",
		ConnectionChannels: map[string]ChannelConfig{
			"weixin-main": {
				WorkspaceRoot: "/connection",
				SessionMappings: []SessionMapping{
					{RemoteID: "group-1", ChatType: string(ChatGroup), UserID: "other", Scope: "project", WorkspaceRoot: "/other"},
					{RemoteID: "group-1", ChatType: string(ChatGroup), UserID: "user-1", Scope: "project", WorkspaceRoot: "/mapped"},
				},
			},
		},
	}, nil, logger)

	model, root, mode := gw.sessionOptionsForMessage(InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-main",
		ChatType:     ChatGroup,
		ChatID:       "group-1",
		UserID:       "user-1",
	})
	if model != "global-model" || root != "/mapped" || mode != "ask" {
		t.Fatalf("mapped options = %q,%q,%q; want global model, mapped workspace, ask", model, root, mode)
	}

	_, root, _ = gw.sessionOptionsForMessage(InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-main",
		ChatType:     ChatGroup,
		ChatID:       "group-1",
		UserID:       "new-user",
	})
	if root != "/connection" {
		t.Fatalf("unmapped group user workspace = %q, want connection default", root)
	}
}

func TestGatewaySessionOptionsAllowSessionMappingGlobalWorkspace(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		WorkspaceRoot: "/global-default",
		ConnectionChannels: map[string]ChannelConfig{
			"weixin-main": {
				WorkspaceRoot:   "/connection",
				SessionMappings: []SessionMapping{{RemoteID: "dm-1", Scope: "global"}},
			},
		},
	}, nil, logger)

	_, root, _ := gw.sessionOptionsForMessage(InboundMessage{
		Platform:     PlatformWeixin,
		ConnectionID: "weixin-main",
		ChatType:     ChatDM,
		ChatID:       "dm-1",
	})
	if root != "" {
		t.Fatalf("global mapping workspace = %q, want empty global workspace", root)
	}
}

func TestSessionStateMatchesRuntimeRejectsWorkspaceOrModelMismatch(t *testing.T) {
	ctrl := control.New(control.Options{WorkspaceRoot: "/old"})
	defer ctrl.Close()
	state := &sessionState{ctrl: ctrl, model: "model-a"}

	if !sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-a", workspaceRoot: "/old"}) {
		t.Fatal("session should match the controller workspace and model")
	}
	if sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-a", workspaceRoot: "/new"}) {
		t.Fatal("session matched a different workspace root")
	}
	if sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-b", workspaceRoot: "/old"}) {
		t.Fatal("session matched a different model")
	}
}

func TestSessionStateMatchesRuntimeRejectsAttachedSessionPathMismatch(t *testing.T) {
	root := t.TempDir()
	pathA := filepath.Join(root, "a.jsonl")
	pathB := filepath.Join(root, "b.jsonl")
	ctrl := control.New(control.Options{WorkspaceRoot: root, SessionPath: pathA})
	defer ctrl.Close()
	state := &sessionState{ctrl: ctrl, model: "model-a", workspaceRoot: root, sessionPath: pathA}

	if !sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-a", workspaceRoot: root, sessionPath: pathA}) {
		t.Fatal("attached session should match the same pinned path")
	}
	if sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-a", workspaceRoot: root, sessionPath: pathB}) {
		t.Fatal("attached session matched a different path")
	}
	if sessionStateMatchesRuntime(state, sessionRuntimeProfile{model: "model-a", workspaceRoot: root}) {
		t.Fatal("attached session matched an unpinned profile")
	}
}

func TestGatewaySessionOptionsPreferRemoteRouteOverride(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw := NewGateway(GatewayConfig{
		Model:            "global-model",
		WorkspaceRoot:    "/global",
		ToolApprovalMode: "ask",
		ConnectionChannels: map[string]ChannelConfig{
			"feishu-lark": {Model: "lark-model", WorkspaceRoot: "/lark", ToolApprovalMode: "auto"},
		},
		Routes: []RouteConfig{{
			ConnectionID: "feishu-lark",
			ChatType:     ChatGroup,
			ChatID:       "group-1",
			Channel:      ChannelConfig{Model: "route-model", WorkspaceRoot: "/route", ToolApprovalMode: "yolo"},
		}},
	}, nil, logger)

	model, root, mode := gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformFeishu, ConnectionID: "feishu-lark", ChatType: ChatGroup, ChatID: "group-1"})
	if model != "route-model" || root != "/route" || mode != "yolo" {
		t.Fatalf("route options = %q,%q,%q; want route override", model, root, mode)
	}
	model, root, mode = gw.sessionOptionsForMessage(InboundMessage{Platform: PlatformFeishu, ConnectionID: "feishu-lark", ChatType: ChatGroup, ChatID: "group-2"})
	if model != "lark-model" || root != "/lark" || mode != "auto" {
		t.Fatalf("non-matching options = %q,%q,%q; want connection override", model, root, mode)
	}
}

func TestBotSessionDirUsesProjectWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	got := botSessionDir(root)
	if got == "" || got == botSessionDir("") {
		t.Fatalf("project session dir = %q, want project-specific dir", got)
	}
}

// A persisted session_mappings binding must resolve to the mapped session file
// at session-profile time — before this, the binding was display-only and every
// gateway restart opened a fresh session for the chat (#6917, #6934).
func TestSessionProfileConsumesPersistedMapping(t *testing.T) {
	dir := t.TempDir()
	mapped := filepath.Join(dir, "chat.jsonl")
	if err := os.WriteFile(mapped, []byte(`{"role":"user","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gw := &BotGateway{
		cfg: GatewayConfig{
			ConnectionChannels: map[string]ChannelConfig{
				"conn-1": {SessionMappings: []SessionMapping{{
					RemoteID:  "chat-42",
					SessionID: "path:" + mapped,
				}}},
			},
		},
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		sessionOverrides: map[string]sessionRuntimeOverride{},
	}
	msg := InboundMessage{ConnectionID: "conn-1", ChatID: "chat-42", ChatType: ChatDM}

	profile := gw.sessionProfileForMessage(msg)
	if canonicalBotPath(profile.sessionPath) != canonicalBotPath(mapped) {
		t.Fatalf("profile.sessionPath = %q, want mapped %q", profile.sessionPath, mapped)
	}
	if !profile.sessionPathOptional {
		t.Fatal("mapping-derived path must be optional (degradable), not an attach-style hard binding")
	}

	// A missing target falls back to the deterministic per-chat path instead of
	// a fresh timestamp session, keeping the chat on one stable file.
	if err := os.Remove(mapped); err != nil {
		t.Fatal(err)
	}
	profile = gw.sessionProfileForMessage(msg)
	if profile.sessionPath == "" {
		t.Fatal("missing mapped file should fall back to a stable chat path, got empty")
	}
	if !profile.sessionPathOptional {
		t.Fatal("stable fallback must stay optional (degradable)")
	}

	// An /attach override outranks the mapping.
	gw.sessionOverrides[BuildSessionKey(msg.Session())] = sessionRuntimeOverride{sessionPath: filepath.Join(dir, "attached.jsonl")}
	profile = gw.sessionProfileForMessage(msg)
	if profile.sessionPathOptional {
		t.Fatal("attach override must stay a hard binding")
	}
}

// Without any persisted mapping or /attach binding, the session profile must
// resolve to a deterministic per-chat file so the same chat reuses one
// conversation across restarts instead of spawning a fresh timestamp session
// per message (the chat-side analogue of dsh-dingtalk-channel's `ding-<chatId>`).
func TestSessionProfileFallsBackToStableChatPath(t *testing.T) {
	dir := t.TempDir()
	gw := &BotGateway{
		cfg: GatewayConfig{
			WorkspaceRoot: dir,
			Channels:      map[Platform]ChannelConfig{},
			ConnectionChannels: map[string]ChannelConfig{
				"conn-1": {WorkspaceRoot: dir},
			},
		},
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		sessionOverrides: map[string]sessionRuntimeOverride{},
	}
	dm := InboundMessage{Platform: PlatformFeishu, ConnectionID: "conn-1", ChatID: "oc_abc", ChatType: ChatDM}
	dmProfile := gw.sessionProfileForMessage(dm)
	if dmProfile.sessionPath == "" {
		t.Fatal("DM without a mapping must resolve to a stable session path")
	}
	if !dmProfile.sessionPathOptional {
		t.Fatal("stable fallback path must be optional (degradable), like a mapping")
	}
	// Same chat, repeated messages: identical path.
	if again := gw.sessionProfileForMessage(dm); canonicalBotPath(again.sessionPath) != canonicalBotPath(dmProfile.sessionPath) {
		t.Fatalf("same DM chat must map to one stable file: first=%q second=%q", dmProfile.sessionPath, again.sessionPath)
	}
	// Different chat: different file.
	other := InboundMessage{Platform: PlatformFeishu, ConnectionID: "conn-1", ChatID: "oc_xyz", ChatType: ChatDM}
	otherProfile := gw.sessionProfileForMessage(other)
	if canonicalBotPath(otherProfile.sessionPath) == canonicalBotPath(dmProfile.sessionPath) {
		t.Fatalf("different chats must map to different files, both=%q", otherProfile.sessionPath)
	}
	// Group chat scopes per sender, mirroring BuildSessionKey.
	groupA := InboundMessage{Platform: PlatformFeishu, ConnectionID: "conn-1", ChatID: "oc_grp", ChatType: ChatGroup, UserID: "ou_a"}
	groupB := InboundMessage{Platform: PlatformFeishu, ConnectionID: "conn-1", ChatID: "oc_grp", ChatType: ChatGroup, UserID: "ou_b"}
	pa := gw.sessionProfileForMessage(groupA)
	pb := gw.sessionProfileForMessage(groupB)
	if pa.sessionPath == "" || pb.sessionPath == "" {
		t.Fatal("group messages must resolve to stable session paths")
	}
	if canonicalBotPath(pa.sessionPath) == canonicalBotPath(pb.sessionPath) {
		t.Fatalf("different group senders must map to different files, both=%q", pa.sessionPath)
	}
	if again := gw.sessionProfileForMessage(groupA); canonicalBotPath(again.sessionPath) != canonicalBotPath(pa.sessionPath) {
		t.Fatalf("same group sender must map to one stable file: first=%q second=%q", pa.sessionPath, again.sessionPath)
	}
	// The stable path must live under the resolved session dir and carry a
	// readable, bot-scoped name.
	projectDir := config.ProjectSessionDir(dir)
	if projectDir == "" {
		t.Fatal("ProjectSessionDir must resolve for the test workspace root")
	}
	if !strings.HasPrefix(filepath.Base(dmProfile.sessionPath), "bot-") {
		t.Fatalf("stable path name should be bot-scoped, got %q", filepath.Base(dmProfile.sessionPath))
	}
	if !strings.HasSuffix(dmProfile.sessionPath, ".jsonl") {
		t.Fatalf("stable path must end in .jsonl, got %q", dmProfile.sessionPath)
	}
	if !strings.HasPrefix(dmProfile.sessionPath, projectDir+string(filepath.Separator)) {
		t.Fatalf("stable path must live under the resolved session dir, got %q (want prefix %q)", dmProfile.sessionPath, projectDir)
	}
}

// A state that degraded off its unavailable mapped session must not be torn
// down by the next message re-resolving the mapping — that would spawn a new
// session file per message.
func TestDegradedMappingStateStaysStable(t *testing.T) {
	s := &sessionState{mappingDegraded: true, sessionPath: "", ctrl: stubPathController{}}
	profile := sessionRuntimeProfile{sessionPath: "/some/mapped.jsonl", sessionPathOptional: true}
	if !sessionStateMatchesRuntime(s, profile) {
		t.Fatal("degraded state must keep matching an optional mapped profile")
	}
	hard := sessionRuntimeProfile{sessionPath: "/some/mapped.jsonl"}
	if sessionStateMatchesRuntime(s, hard) {
		t.Fatal("an explicit attach must still force a rebuild")
	}
}
