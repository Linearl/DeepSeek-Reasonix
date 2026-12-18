package main

// binds_remote_model_settings.go — remote 域绑定卷·模型设置与凭据代理面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// settings 快照安装、所有权 pin、代际调和、offer 构建、HTTP 源、端口生命周期与路由注册。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
	"strings"
	"time"
)

func (a *App) installRemoteModelSettingsSnapshot(ctx context.Context, client *http.Client, base, host, workspace, path, ref string, bundle *config.ModelRuntimeSettings, prior remoteModelSettingsStatus) (remoteModelSettingsStatus, error) {
	if !a.reserveCredentialProxyInstall(host, workspace, bundle.OfferID, bundle.Revision, prior.OwnershipIncarnation) {
		a.finishCredentialProxyOffer(host, workspace, bundle.OfferID)
		return prior, fmt.Errorf("remote ownership changed while preparing model settings")
	}
	status, err := applyRemoteModelSettingsSnapshot(ctx, client, base, path, ref, bundle, prior)
	if err != nil {
		if status.OwnershipIncarnation == prior.OwnershipIncarnation && status.OwnershipSeq > prior.OwnershipSeq {
			prior = status
		}
		var rejected *remoteModelSettingsRejection
		if errors.As(err, &rejected) {
			a.reconcileCredentialProxyGenerations(host, workspace, prior, bundle.OfferID)
		} else {
			a.reconcileCredentialProxyGenerations(host, workspace, prior)
		}
		return status, err
	}
	a.reconcileCredentialProxyGenerations(host, workspace, status, bundle.OfferID)
	return status, nil
}

func (a *App) reserveCredentialProxyInstall(host, workspace, offer, revision, incarnation string) bool {
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if owner := p.ownership[credentialProxyScope(host, workspace)]; owner != nil && owner.OwnershipIncarnation == incarnation {
		if owner.pending == nil {
			owner.pending = map[string]string{}
		}
		owner.pending[offer] = revision
		return true
	}
	return false
}

// Only the authenticated GET performed under the current managed connection's
// serve gate may establish a Serve incarnation. Source calls cannot replace it.
func (a *App) pinCredentialProxyOwnership(host, workspace string, status remoteModelSettingsStatus) bool {
	if status.OwnershipIncarnation == "" || status.OwnershipSeq == 0 {
		return false
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ownership == nil {
		p.ownership = map[string]*credentialProxyOwnership{}
	}
	scope := credentialProxyScope(host, workspace)
	if old := p.ownership[scope]; old == nil || old.OwnershipIncarnation != status.OwnershipIncarnation {
		// A new Serve cannot own an unfinished build in the previous process.
		// Preserve routes until its full receipt is reconciled, but release all
		// old-process reservations. Late builders recheck incarnation below.
		if old != nil {
			for _, route := range p.routes {
				if route.scope == scope {
					clear(route.holds)
				}
			}
		}
		p.ownership[scope] = &credentialProxyOwnership{ModelSettingsOwnership: config.ModelSettingsOwnership{OwnershipIncarnation: status.OwnershipIncarnation}}
	}
	return true
}

// Retirement, receipt ordering, and offer release share one route transaction.
// An accepted HTTP request retains its route until it returns. An uncertain
// install retains its hold until a receipt positively identifies that revision.
func (a *App) reconcileCredentialProxyGenerations(host, workspace string, status remoteModelSettingsStatus, offers ...string) bool {
	if status.Version != 1 {
		return false
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	scope := credentialProxyScope(host, workspace)
	authority := p.ownership[scope]
	if authority == nil || authority.OwnershipIncarnation != status.OwnershipIncarnation {
		return false
	}
	accepted := status.OwnershipSeq > authority.OwnershipSeq
	if accepted {
		authority.OwnershipSeq = status.OwnershipSeq
		authority.latest = status
		authority.latest.OwnedRevisions = append([]string(nil), status.OwnedRevisions...)
	} else {
		// A confirmed older install may release its own reservation, but only
		// the newest complete ownership snapshot may drive retirement.
		if len(offers) == 0 {
			return false
		}
		status = authority.latest
	}
	owned := map[string]bool{}
	for _, revision := range status.OwnedRevisions {
		owned[revision] = true
	}
	for offer, revision := range authority.pending {
		if owned[revision] {
			offers = append(offers, offer)
		}
	}
	for _, offer := range offers {
		delete(authority.pending, offer)
	}
	for token, route := range p.routes {
		if route.scope != scope {
			continue
		}
		for _, offer := range offers {
			delete(route.holds, offer)
		}
		if status.UnversionedOwners || owned[route.revision] || len(route.holds) > 0 {
			continue
		}
		route.retired = true
		if route.active == 0 {
			delete(p.routes, token)
		}
	}
	return accepted
}

// Status refreshes already run when foreground/background work settles. Read
// ownership under the manager gate, then reject receipts overtaken by source
// refreshes using the Serve-wide ownership sequence.
func (a *App) refreshRemoteModelOwnership(ctx context.Context, tabID string, client *http.Client, generation uint64) {
	a.remoteMu.Lock()
	manager, ok := a.remoteRuntime.(*desktopRemoteManager)
	a.remoteMu.Unlock()
	if !ok {
		return
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != generation || tab.Settings.Revision == "" {
		a.registry.Mu.Unlock()
		return
	}
	host, workspace, path := tab.Ref.HostID, tab.Ref.Workspace, tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	base, managed := manager.ReadyServeBaseFor(host, workspace)
	if base == "" {
		return
	}

	status, err := remoteModelSettingsRequest(ctx, client, base, path, nil)
	if err == nil && manager.IsCurrent(host, managed) {
		if !a.reconcileCredentialProxyGenerations(host, workspace, status) {
			return
		}
		// Serve may have applied a new snapshot itself for a browser or queued
		// turn. Reflect that acknowledgement on the same bound Desktop target.
		if cfg, loadErr := config.LoadModelRuntimeSnapshot("."); loadErr == nil {
			for _, provider := range cfg.Providers {
				for _, modelID := range provider.ModelList() {
					ref := provider.Name + "/" + modelID
					if remoteSnapshotProviderName(provider.Name, modelID)+"/"+modelID != status.Model || cfg.ModelRuntimeFingerprint(ref) != status.Revision {
						continue
					}
					a.registry.Mu.Lock()
					if current := a.registry.Tabs[tabID]; current == tab && current.Client == client && current.Gen == generation && current.Routing.CurrentPath == path && status.SessionPath == path {
						current.Model, current.Settings.Revision = ref, status.Revision
						current.Settings.Generation, current.Settings.SessionPath = generation, path
						current.Settings.Failure, current.Settings.FailureRevision = "", ""
					}
					a.registry.Mu.Unlock()
				}
			}
		}
	}
}

func (a *App) buildRemoteModelSettings(host, workspace, model string, remotePort int, cfg *config.Config) (*config.ModelRuntimeSettings, string, error) {
	offerID, err := config.NewModelSettingsOfferID()
	if err != nil {
		return nil, "", err
	}
	return a.buildRemoteModelSettingsOffer(host, workspace, model, remotePort, cfg, offerID)
}

func (a *App) buildRemoteModelSettingsOffer(host, workspace, model string, remotePort int, cfg *config.Config, offerID string) (_ *config.ModelRuntimeSettings, _ string, buildErr error) {
	defer func() {
		if buildErr != nil {
			a.finishCredentialProxyOffer(host, workspace, offerID)
		}
	}()
	revision := cfg.ModelRuntimeFingerprint(model)
	bundle := &config.ModelRuntimeSettings{OfferID: offerID, Revision: revision, ProxyURL: fmt.Sprintf("http://127.0.0.1:%d", remotePort), Credentials: map[string]string{}, Preferences: cfg.RuntimeModelPreferences()}
	refs := map[string]string{}
	for _, base := range cfg.Providers {
		if !base.Configured() || !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, base.Name) {
			continue
		}
		for _, modelID := range base.ModelList() {
			ref := base.Name + "/" + modelID
			entry, ok := cfg.ResolveModel(ref)
			if !ok {
				continue
			}
			route, err := a.applyCredentialProxySnapshot(host, workspace, ref, cfg, revision, offerID)
			if err != nil {
				return nil, "", err
			}
			p := *entry
			p.Name = remoteSnapshotProviderName(base.Name, modelID)
			p.ModelsURL, p.BalanceURL, p.APIKeyEnv = "", "", ""
			p.Headers, p.ExtraBody = nil, nil
			p.NoProxy = true
			p.Model, p.Default, p.Models = modelID, "", nil
			bundle.Providers = append(bundle.Providers, p)
			bundle.Credentials[p.Name] = route.token
			if ref == model {
				bundle.SourceToken = route.token
			}
			refs[ref] = p.Name + "/" + modelID
			if modelID == base.DefaultModel() {
				refs[base.Name] = refs[ref]
			}
		}
	}
	mapRef := func(ref string) string {
		if mapped := refs[ref]; mapped != "" {
			return mapped
		}
		return ref
	}
	p := &bundle.Preferences
	p.PlannerModel, p.VisionModel, p.WebSearchModel = mapRef(p.PlannerModel), mapRef(p.VisionModel), mapRef(p.WebSearchModel)
	p.GuardianModel, p.RecoveryModel, p.SubagentModel = mapRef(p.GuardianModel), mapRef(p.RecoveryModel), mapRef(p.SubagentModel)
	p.SubagentModels = map[string]string{}
	for name, ref := range cfg.Agent.SubagentModels {
		p.SubagentModels[name] = mapRef(ref)
	}
	if refs[model] == "" {
		return nil, "", fmt.Errorf("no available remote model in saved settings")
	}
	bundle.References = refs
	return bundle, refs[model], nil
}

func (a *App) finishCredentialProxyOffer(host, workspace, offerID string) {
	if offerID == "" {
		return
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	scope := credentialProxyScope(host, workspace)
	for _, route := range p.routes {
		if route.scope == scope {
			delete(route.holds, offerID)
		}
	}
}

// A managed Serve can refresh at its own run boundary, including durable
// inbox dispatch. Authentication is the currently owned immutable route token;
// the request cannot choose a local workspace or disclose a real credential.
func (a *App) serveModelSettingsSource(w http.ResponseWriter, r *http.Request, route *credProxyRoute) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request config.ModelSettingsSourceRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || len(request.OfferID) != 32 || (request.Mode != "prepare" && request.Mode != "finish") {
		http.Error(w, "invalid model settings request", http.StatusBadRequest)
		return
	}
	if _, err := hex.DecodeString(request.OfferID); err != nil {
		http.Error(w, "invalid model settings offer", http.StatusBadRequest)
		return
	}
	offers := []string{request.PreviousOfferID}
	if request.Mode == "finish" {
		offers = append(offers, request.OfferID)
	}
	if !a.reconcileCredentialProxyGenerations(route.host, route.workspace, remoteModelSettingsStatus{ModelSettingsOwnership: request.ModelSettingsOwnership, Version: 1, OwnedRevisions: request.OwnedRevisions, UnversionedOwners: request.UnversionedOwners}, offers...) {
		http.Error(w, "stale model settings ownership", http.StatusConflict)
		return
	}
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		http.Error(w, "cannot read saved model settings", http.StatusServiceUnavailable)
		return
	}
	model := request.Model
	if model == "" {
		model = route.ref
	}
	model, err = resolveModelSettingsRuntime(cfg, model)
	if err != nil {
		http.Error(w, "choose an available model in Desktop Settings before starting another run", http.StatusConflict)
		return
	}
	response := config.ModelSettingsSourceResponse{Version: 1, Revision: cfg.ModelRuntimeFingerprint(model)}
	if request.Mode == "prepare" && request.AppliedRevision != response.Revision {
		if request.RemotePort < 1 || request.RemotePort > 65535 {
			http.Error(w, "invalid credential tunnel port", http.StatusBadRequest)
			return
		}
		response.Settings, response.Ref, err = a.buildRemoteModelSettingsOffer(route.host, route.workspace, model, request.RemotePort, cfg, request.OfferID)
		if err != nil {
			http.Error(w, "cannot prepare saved model settings", http.StatusConflict)
			return
		}
		if !a.reserveCredentialProxyInstall(route.host, route.workspace, request.OfferID, response.Revision, request.OwnershipIncarnation) {
			a.finishCredentialProxyOffer(route.host, route.workspace, request.OfferID)
			http.Error(w, "model settings owner was replaced", http.StatusConflict)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// ensureRemoteModelSettings is the Desktop remote run-admission boundary.
// Approval/ask/steer replies bypass it because they belong to the accepted run.
// The returned generation scopes the admission (revision or legacy skip) to one
// tab generation; callers must re-admit before a target that no longer runs it.
func (a *App) ensureRemoteModelSettings(tabID string) (string, uint64, error) {
	if !a.registry.RemoteTabLocalProxy(tabID) {
		return "", 0, nil
	}
	for {
		cfg, err := config.LoadModelRuntimeSnapshot(".")
		if err != nil {
			return "", 0, err
		}
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		if tab == nil {
			a.registry.Mu.Unlock()
			return "", 0, fmt.Errorf("remote session is no longer available")
		}
		model, applied, generation, path := tab.Model, tab.Settings.Revision, tab.Gen, tab.Routing.CurrentPath
		valid := tab.Settings.Generation == generation && tab.Settings.SessionPath == path
		// Generation 0 is an unrecorded verdict, not a legacy one: fresh and
		// restored tabs run generation 0 before their first attachment.
		unsupported := tab.Settings.UnsupportedGen != 0 && tab.Settings.UnsupportedGen == generation
		a.registry.Mu.Unlock()
		if unsupported {
			return "", generation, nil
		}
		if model == "" {
			model = resolveNewSessionModel(cfg)
		}
		desired := cfg.ModelRuntimeFingerprint(model)
		if valid && applied == desired {
			return applied, generation, nil
		}
		next, err := resolveModelSettingsRuntime(cfg, model)
		if err == nil {
			err = a.SetRemoteTabModel(tabID, next)
		}
		if err != nil {
			if isRemoteModelSettingsUnsupported(err) {
				// A legacy Serve cannot apply snapshots; admit without a revision
				// only when the verdict belongs to the current connection.
				a.registry.Mu.Lock()
				current := a.registry.Tabs[tabID]
				recorded := current == tab && current.Gen == generation && current.Routing.CurrentPath == path
				if recorded {
					current.Settings.UnsupportedGen = generation
				}
				a.registry.Mu.Unlock()
				if !recorded {
					// A reconnect replaced the probe's target mid-flight; the
					// replacement Serve may speak the protocol, so re-probe it
					// instead of admitting against the retired fence.
					continue
				}
				return "", generation, nil
			}
			a.registry.Mu.Lock()
			if current := a.registry.Tabs[tabID]; current == tab && current.Gen == generation && current.Routing.CurrentPath == path {
				current.Settings.Failure = modelSettingsIssue("apply_failed", err).Message
				current.Settings.FailureRevision = desired
			}
			a.registry.Mu.Unlock()
			return "", 0, fmt.Errorf("model settings were saved but the remote session could not apply them: %w", err)
		}
		a.registry.Mu.Lock()
		acknowledged := tab.Settings.Revision != "" && tab.Settings.Generation == tab.Gen && tab.Settings.SessionPath == tab.Routing.CurrentPath
		a.registry.Mu.Unlock()
		if !acknowledged {
			return "", 0, fmt.Errorf("remote session did not acknowledge the saved model settings")
		}
		// Read the current file again: another save may have won during the
		// remote build. Never admit a new request with that stale completion.
	}
}

func (a *App) appendRemoteModelSettingsStatus(result *ModelSettingsResult) {
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		return
	} // the global read failure is already in the result
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	for _, tab := range a.registry.Tabs {
		if tab == nil {
			continue
		}
		host, ok := cfg.RemoteHost(tab.Ref.HostID)
		if !ok || !host.CredentialProxyEnabled() {
			continue
		}
		model := tab.Model
		if model == "" {
			model = resolveNewSessionModel(cfg)
		}
		desired := cfg.ModelRuntimeFingerprint(model)
		// Generation 0 is an unrecorded verdict: a not-yet-attached tab has not
		// probed any Serve and must stay pending, not claim not_required.
		if tab.Settings.UnsupportedGen != 0 && tab.Settings.UnsupportedGen == tab.Gen {
			// Legacy targets never apply snapshots, so report them as not required
			// instead of leaving the settings receipt pending indefinitely.
			result.Targets = append(result.Targets, ModelSettingsTarget{TabID: tab.Id, Title: tab.TopicTitle, Application: "not_required", AppliedRevision: tab.Settings.Revision, DesiredRevision: desired})
			continue
		}
		state := "applied"
		if tab.Settings.Revision != desired || tab.Settings.Generation != tab.Gen || tab.Settings.SessionPath != tab.Routing.CurrentPath {
			state = "pending"
			if tab.Settings.Failure != "" && tab.Settings.FailureRevision == desired {
				state = "failed"
				result.Application = "failed"
				result.Issues = append(result.Issues, ModelSettingsIssue{Code: "remote_apply_failed", Message: tab.Settings.Failure})
			} else if result.Application != "failed" {
				result.Application = "pending"
			}
		}
		result.Targets = append(result.Targets, ModelSettingsTarget{TabID: tab.Id, Title: tab.TopicTitle, Application: state, AppliedRevision: tab.Settings.Revision, DesiredRevision: desired})
	}
}

// credentialProxyPort returns the proxy's loopback port, starting the proxy
// on first use.
func (a *App) credentialProxyPort() (int, error) {
	a.credProxyMu.Lock()
	defer a.credProxyMu.Unlock()
	if a.credProxy != nil {
		return a.credProxy.port, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("credential proxy: listen: %w", err)
	}
	p := &credentialProxy{ln: ln, port: ln.Addr().(*net.TCPAddr).Port, routes: map[string]*credProxyRoute{}}
	p.modelSettingsSource = a.serveModelSettingsSource
	server := &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
	p.server = server
	a.credProxy = p
	procutil.GoSafe("credentialProxy", func() { _ = server.Serve(ln) }, a.panicSink)
	return p.port, nil
}

func (a *App) closeCredentialProxy() {
	a.credProxyMu.Lock()
	defer a.credProxyMu.Unlock()
	if a.credProxy != nil {
		a.credProxy.close()
		a.credProxy = nil
	}
}

// credentialProxySecret loads (creating on first use) the persisted random
// secret every virtual token derives from. Rotating it revokes all tokens.
func (a *App) credentialProxySecret() (string, error) {
	desktopremote.RemotePrefsMu.Lock()
	defer desktopremote.RemotePrefsMu.Unlock()
	p, err := updateRemotePrefsLocked(func(p *remotePrefs) (bool, error) {
		if p.CredentialProxySecret != "" {
			return false, nil
		}
		buf := make([]byte, 32)
		if _, err := crand.Read(buf); err != nil {
			return false, fmt.Errorf("credential proxy: generate secret: %w", err)
		}
		p.CredentialProxySecret = hex.EncodeToString(buf)
		return true, nil
	})
	if err != nil {
		return "", fmt.Errorf("credential proxy: persist secret: %w", err)
	}
	return p.CredentialProxySecret, nil
}

// registerCredentialProxyRoute binds one workspace token to the current
// desktop default provider without exposing its real key to the remote.
func (a *App) registerCredentialProxyRoute(hostID, workspace string) (credentialProxyRouteInfo, error) {
	cfg, err := config.Load()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	ref := strings.TrimSpace(cfg.DefaultModel)
	if workspaceModel := a.registry.DesktopModelForWorkspace(hostID, workspace); workspaceModel != "" {
		ref = workspaceModel
	}
	return a.applyCredentialProxyModel(hostID, workspace, ref)
}

// desktopModelForWorkspace deterministically selects the newest tab-owned
// model for a workspace; map iteration order must never choose a route.

func (a *App) applyCredentialProxyModel(hostID, workspace, ref string) (credentialProxyRouteInfo, error) {
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	return a.applyCredentialProxySnapshot(hostID, workspace, ref, cfg)
}

func (a *App) applyCredentialProxySnapshot(hostID, workspace, ref string, cfg *config.Config, generation ...string) (credentialProxyRouteInfo, error) {
	port, err := a.credentialProxyPort()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	a.credProxyMu.Lock()
	proxy := a.credProxy
	a.credProxyMu.Unlock()
	if proxy == nil {
		return credentialProxyRouteInfo{}, fmt.Errorf("credential proxy: not running")
	}
	// Route tokens include the canonical desktop model ref. Never mutate the
	// route held by an in-flight controller during a model switch.
	secret, err := a.credentialProxySecret()
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	revision := cfg.ModelRuntimeFingerprint(ref)
	if len(generation) > 0 {
		revision = generation[0]
	}
	token := credentialProxyModelTokenFor(secret, hostID, workspace, ref, revision)
	up, err := proxy.resolveAndSetRoute(token, ref, func() (proxyUpstream, error) {
		up, err := resolveProxyProvider(cfg, ref)
		up.scope, up.revision = credentialProxyScope(hostID, workspace), revision
		up.host, up.workspace = hostID, workspace
		if len(generation) > 1 {
			up.offerID = generation[1]
		}
		return up, err
	})
	if err != nil {
		return credentialProxyRouteInfo{}, err
	}
	return credentialProxyRouteInfo{token: token, model: up.model, kind: up.kind, port: port, revision: revision}, nil
}
