package desktopremote

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
)

// attach.go — tl2083 波3 批5：attach 编排自 main（binds_remote.go）迁入。
// 握手→preflight→装泵→开流栅栏→会话进入→提交 attach 响应→就绪标记，全程
// registry 状态机方法+包内 serve 会话层；panic 归集经既有 PanicSink hook。
// 内核（Connect/EnsureServer）与 bootstrap 编排留 main（Kernel 接缝判据），
// 由 shell 传入已派生的 ctx。

// AttachRemoteTabServe performs the serve attach for one tab generation: the
// handshake opens the all-session event pump, session entry reconciles the
// requested target, and the attach response commits only while the tab still
// owns the foreground route. The returned bool reports whether the requested
// session was actually entered (a busy serve keeps the current session).
func (r *Registry) AttachRemoteTabServe(ctx context.Context, tabID, base, token, instanceID string, opts RemoteTabOpenOptions) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	client, err := NewServeHTTPClient(base)
	if err != nil {
		return false, err
	}
	if err := ServeHandshake(callCtx, client, base, token); err != nil {
		log.Printf("[remote] attachRemoteTabServe: handshake FAILED tab=%s base=%q err=%v", tabID, base, err)
		return false, err
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab == nil {
		return false, fmt.Errorf("remote tab %q closed during bootstrap", tabID)
	}
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()

	// Resolve every non-new target before opening the all-session pump. A
	// detached controller may replay pending prompts as soon as /resume starts;
	// publishing its route first keeps those frames on the foreground surface.
	focusOnly := !opts.NewSession && strings.TrimSpace(opts.SessionName) == "" && strings.TrimSpace(opts.SessionPath) == ""
	var target ServeSessionEntry
	if !opts.NewSession {
		target, err = PreflightRemoteSessionTarget(callCtx, client, base, opts)
		if err != nil {
			return false, err
		}
	}

	pumpCtx, gen, attachPathRevision, err := r.InstallTabAttachPump(ctx, tabID, tab, client, base, token, target.Path, !opts.NewSession)
	if err != nil {
		return false, err
	}

	opened := make(chan error, 1)
	procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabPump", func() { r.RemoteTabPump(pumpCtx, tabID, gen, opened) }, r.hooks.PanicSink)
	select {
	case err = <-opened:
		if err != nil {
			r.RetireRemoteTabGeneration(tabID, gen)
			return false, err
		}
	case <-callCtx.Done():
		r.RetireRemoteTabGeneration(tabID, gen)
		return false, callCtx.Err()
	}
	entered := true
	if !focusOnly {
		enterOpts := opts
		if !opts.NewSession {
			enterOpts.SessionName, enterOpts.SessionPath, enterOpts.SessionTitle = target.Name, target.Path, target.Title
		}
		target, err = EnterRemoteSessionTarget(callCtx, client, base, enterOpts)
		entered = err == nil
	}
	if err != nil {
		// A busy serve refuses session transitions with 409 but retains its
		// usable current session. Keep the attach so pending work remains visible.
		if RemoteSessionTransitionBusy(err) {
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession BUSY (attached to current session) tab=%s err=%v", tabID, err)
			entered = false
			target, _ = ServeCurrentSession(callCtx, client, base)
		} else if RemoteSessionTakenOver(err) {
			// A local runtime on the serve host owns the session. Pin the tab to
			// the requested session as a read-only spectator: the mirror's frames
			// route here, /history and /status serve the file-backed view, and
			// the take-back banner drives /reclaim. No serve-frontend transition
			// ran, but the tab must stay attached to render the mirror.
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession TAKEN OVER (read-only spectator) tab=%s session=%q err=%v", tabID, target.Path, err)
			entered = false
			if strings.TrimSpace(target.Path) == "" {
				current, _ := ServeCurrentSession(callCtx, client, base)
				target = current
			}
			target.TakenOver = true
		} else {
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession FAILED tab=%s err=%v", tabID, err)
			r.RetireRemoteTabGeneration(tabID, gen)
			return false, err
		}
	}
	if !r.CommitTabAttachResponse(tabID, tab, gen, attachPathRevision, target, opts.NewSession) {
		entered = false
	}
	if !r.TabStreamStable(callCtx, tabID, gen) {
		return false, fmt.Errorf("remote tab %q event stream closed during session attach", tabID)
	}
	r.Mu.Lock()
	if current := r.Tabs[tabID]; current == tab && current.Gen == gen {
		current.Session.InstanceID = instanceID
	}
	r.Mu.Unlock()
	// A 200 response is only the stream-open barrier. The stream can still die
	// while /new or /resume is in flight; publish readiness only if its pump has
	// not already moved this same generation into reconnecting/error.
	if !r.MarkTabAttached(tabID, gen) {
		return false, fmt.Errorf("remote tab %q event stream closed during session attach", tabID)
	}
	return entered, nil
}
