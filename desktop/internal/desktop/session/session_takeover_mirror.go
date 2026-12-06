package session

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/eventwire"
)

// session_takeover_mirror.go — tl2011 D 批 takeover 簇（包142 T1）迁移自根
// session_takeover.go 的镜像类型与全部方法。分层归属=域服务；禁 import 壳与
// 前端类型。
//
// tl2010e 回归 main 判语随类型走：takeover 镜像类型（WIP 曾移入 tabcore，接口
// 反转后回归）——tabcore 侧只留 EventMirror 接口（ForwardEvent）与
// TabEventSink.TakeoverMirror atomic.Pointer 挂载点。
//
// 宿主耦合反转：原 m.app *App 直连 → m.host *TakeoverHost（装配点 main
// takeoverHost()）+ m.reg *TakeoverRegistry（detach 自摘注册表）。导出面按
// tl2010e「字段全导出」先例收窄为「测试与跨包所需」：test 直构字面量所需
// （SessionPath/Client/Record/Grant/Wake/ReleaseHandoff/BindingRevision/Returned）
// 导出，mu 纪律字段（tabID/sink/queue/pendingReturn/...）保持 unexported。

// takeoverMirrorMaxQueue/FlushEvery/Heartbeat 原 const 值语义原样
// （MaxQueue=eventwire.MirrorBatchMaxFrames；FlushEvery=120ms；Heartbeat=5s）。
const (
	takeoverMirrorMaxQueue   = eventwire.MirrorBatchMaxFrames
	takeoverMirrorFlushEvery = 120 * time.Millisecond
	takeoverMirrorHeartbeat  = 5 * time.Second
)

// TakeoverMirrorMaxQueue 导出只读别名（根测试消费原 takeoverMirrorMaxQueue）。
const TakeoverMirrorMaxQueue = takeoverMirrorMaxQueue

// handoffModeInterruptLocal 原 const（demote 中断模式名），值语义原样。
const handoffModeInterruptLocal = "interrupt"

type TakeoverMirror struct {
	host *TakeoverHost
	reg  *TakeoverRegistry
	key  string

	// SessionPath 是镜像的会话转录路径（test 直构所需，导出）。
	SessionPath string

	// sendMu serializes every binding user and writer: HTTP forwarding,
	// re-adoption, grant replacement, reverse reservation, and mirror-end.
	// Code holding sendMu may take mu; the inverse order is forbidden.
	//（原注释随走；sendMu 语义面未变）
	sendMu sync.Mutex
	mu     sync.Mutex

	// 以下绑定字段由 mu 纪律（原样）；包内方法在 mu 下读写。
	tabID           string
	sink            *tabcore.TabEventSink
	Client          *http.Client // test 直构所需，导出（读写仍走 mu 语义路径）
	Record          TakeoverServeRecord
	Grant           TakeoverGrant
	BindingRevision uint64
	queue           eventwire.MirrorQueue

	pendingReturn  *agent.SessionLease
	returnNextTry  time.Time
	returnBackoff  time.Duration
	ReleaseHandoff func(*agent.SessionLease, string, string) error // test 注入所需，导出

	reclaimRequested    atomic.Bool
	Returned            atomic.Bool // test 读所需，导出
	Stopping            atomic.Bool
	consecutiveFailures int32
	stop                chan struct{}
	done                chan struct{}
	Wake                chan struct{} // test 直构所需，导出
	stopOnce            sync.Once
	detachOnce          sync.Once
}

// NewTakeoverMirror 组装镜像（原 newTakeoverMirror；test 与包内构造共用）。
func NewTakeoverMirror(host *TakeoverHost, reg *TakeoverRegistry, key, tabID, sessionPath string, sink *tabcore.TabEventSink, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) *TakeoverMirror {
	return newTakeoverMirror(host, reg, key, tabID, sessionPath, sink, record, client, grant)
}

func newTakeoverMirror(host *TakeoverHost, reg *TakeoverRegistry, key, tabID, sessionPath string, sink *tabcore.TabEventSink, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) *TakeoverMirror {
	return &TakeoverMirror{
		host: host, reg: reg, key: key,
		SessionPath: sessionPath, tabID: tabID, sink: sink,
		Record: record, Client: client, Grant: grant, BindingRevision: 1,
		stop: make(chan struct{}), done: make(chan struct{}), Wake: make(chan struct{}, 1),
	}
}

// ForwardEvent implements tabcore.EventMirror：sink 侧转发入口（tl2010e 接口
// 反转的镜像半边）。
func (m *TakeoverMirror) ForwardEvent(e event.Event) {
	if m == nil {
		return
	}
	wired := eventwire.ToWire(e)
	m.mu.Lock()
	m.queue.Push(wired)
	m.mu.Unlock()
	select {
	case m.Wake <- struct{}{}:
	default:
	}
}

// ── 宿主管道 nil 安全包装（生产恒装；裸测试未装配=按错误走既有失败路径）──

func (m *TakeoverMirror) serveURLOf(base, path string) (string, error) {
	if m.host == nil || m.host.ServeURL == nil {
		return "", fmt.Errorf("takeover host unavailable: serve URL plumbing not wired")
	}
	return m.host.ServeURL(base, path), nil
}

func (m *TakeoverMirror) serveDoOf(ctx context.Context, client *http.Client, method, rawURL string, body []byte) (*http.Response, error) {
	if m.host == nil || m.host.ServeDo == nil {
		return nil, fmt.Errorf("takeover host unavailable: serve HTTP plumbing not wired")
	}
	return m.host.ServeDo(ctx, client, method, rawURL, body)
}

// holdPendingReturn transfers a failed takeover target into the mirror. The
// tab's prior state stays intact while this independent lease fences out third
// writers until its reverse reservation is durably published.
// （原注释随走）
func (m *TakeoverMirror) HoldPendingReturn(lease *agent.SessionLease) {
	if m == nil || lease == nil {
		return
	}
	m.mu.Lock()
	if m.pendingReturn != nil && m.pendingReturn != lease {
		m.mu.Unlock()
		lease.Release()
		return
	}
	m.pendingReturn = lease
	m.returnBackoff = 200 * time.Millisecond
	m.returnNextTry = time.Now()
	m.mu.Unlock()
	select {
	case m.Wake <- struct{}{}:
	default:
	}
}

func (m *TakeoverMirror) ReturnLeaseAfterFailedTakeover(lease *agent.SessionLease) {
	m.HoldPendingReturn(lease)
}

// retryPendingReturn reports true only when it published a pending reverse
// reservation. The run loop then ends the mirror from its own goroutine,
// avoiding stop/join self-deadlock.（原注释随走）
func (m *TakeoverMirror) RetryPendingReturn(force bool) bool {
	if m == nil {
		return false
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	lease := m.pendingReturn
	grant := m.Grant
	nextTry := m.returnNextTry
	release := m.ReleaseHandoff
	m.mu.Unlock()
	if lease == nil || (!force && time.Now().Before(nextTry)) {
		return false
	}
	var err error
	if release != nil {
		err = release(lease, grant.SourceWriterID, grant.ReturnHandoffID)
	} else {
		err = lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pendingReturn != lease {
		return false
	}
	if err == nil {
		m.pendingReturn = nil
		m.returnBackoff = 0
		m.returnNextTry = time.Time{}
		// Fence grant replacement before the run loop sends mirror-end. A new
		// registration will create its own mirror instead of rotating the
		// generation whose target lease was just returned.
		m.Returned.Store(true)
		return true
	}
	if m.returnBackoff <= 0 {
		m.returnBackoff = 200 * time.Millisecond
	} else {
		m.returnBackoff = min(m.returnBackoff*2, 5*time.Second)
	}
	m.returnNextTry = time.Now().Add(m.returnBackoff)
	return false
}

// finalizePendingReturn runs at final app teardown. A reservation that still
// cannot be written keeps its lease until this point, then releases the OS
// lock without sending mirror-end; Serve will recover it as a vanished writer.
// （原注释随走）
func (m *TakeoverMirror) finalizePendingReturn() bool {
	if m == nil {
		return true
	}
	if m.RetryPendingReturn(true) {
		return true
	}
	m.mu.Lock()
	lease := m.pendingReturn
	m.pendingReturn = nil
	m.mu.Unlock()
	if lease != nil {
		lease.Release()
		return false
	}
	return true
}

func (m *TakeoverMirror) SnapshotClient() (*http.Client, TakeoverServeRecord, string, TakeoverGrant) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Client, m.Record, m.tabID, m.Grant
}

func (m *TakeoverMirror) SnapshotBinding() (*http.Client, TakeoverServeRecord, string, TakeoverGrant, uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Client, m.Record, m.tabID, m.Grant, m.BindingRevision
}

func (m *TakeoverMirror) BindingCurrent(client *http.Client, grant TakeoverGrant, revision uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Client == client && m.Grant.MirrorID == grant.MirrorID && m.BindingRevision == revision
}

func (m *TakeoverMirror) run(initialClient *http.Client, initialRecord TakeoverServeRecord) {
	defer close(m.done)
	m.mu.Lock()
	if m.Client == nil {
		m.Client = initialClient
		m.Record = initialRecord
	}
	m.mu.Unlock()

	flushTimer := time.NewTimer(time.Hour)
	if !flushTimer.Stop() {
		<-flushTimer.C
	}
	heartbeat := time.NewTicker(takeoverMirrorHeartbeat)
	retryReturn := time.NewTicker(250 * time.Millisecond)
	defer flushTimer.Stop()
	defer heartbeat.Stop()
	defer retryReturn.Stop()
	flushArmed := false
	for {
		select {
		case <-m.stop:
			m.flushOnce(context.Background())
			return
		case <-m.Wake:
			if !flushArmed {
				flushTimer.Reset(takeoverMirrorFlushEvery)
				flushArmed = true
			}
			continue
		case <-flushTimer.C:
			flushArmed = false
			if !m.PushOnce(false) {
				return
			}
		case <-heartbeat.C:
			if !m.PushOnce(true) {
				return
			}
		case <-retryReturn.C:
			if m.RetryPendingReturn(false) {
				m.detach()
				m.MirrorEnd()
				return
			}
		}
		// A mirror whose tab is gone entirely (closed, not detached) ends
		// itself so Serve can hand the session back to the remote side.
		if !callTabLive(m.host, m.SessionPath) {
			m.detach()
			m.MirrorEnd()
			return
		}
	}
}

func (m *TakeoverMirror) PushOnce(heartbeat bool) bool {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	return m.pushOnceLocked(heartbeat)
}

func (m *TakeoverMirror) pushOnceLocked(heartbeat bool) bool {
	if m.Returned.Load() {
		return false
	}
	client, record, _, grant, revision := m.SnapshotBinding()
	if client == nil || grant.MirrorID == "" {
		return true
	}
	frames := m.drainQueue()
	if len(frames) == 0 && !heartbeat {
		return true
	}
	marshal := func(batch []eventwire.Event) ([]byte, error) {
		return json.Marshal(map[string]any{
			"sessionPath": m.SessionPath, "mirrorId": grant.MirrorID, "frames": batch,
		})
	}
	batch, remainder, payload, err := eventwire.MarshalMirrorBatch(frames, eventwire.MirrorBatchMaxBytes, marshal)
	if err == nil && len(batch) == 0 && len(frames) > 0 && len(remainder) > 0 {
		remainder = remainder[1:]
	}
	m.requeue(remainder)
	if err != nil {
		m.requeue(batch)
		return true
	}
	rawURL, urlErr := m.serveURLOf(record.Base, "/external/frames")
	if urlErr != nil {
		m.requeue(batch)
		return true
	}
	if len(batch) == 0 && len(frames) > 0 {
		m.wakeIfQueued()
		if !heartbeat {
			return true
		}
		payload, _ = marshal(nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	resp, err := m.serveDoOf(ctx, client, http.MethodPost, rawURL, payload)
	if err != nil {
		cancel()
		if !m.BindingCurrent(client, grant, revision) {
			return true
		}
		m.requeue(batch)
		return m.retryAdoptOrDemote(client, grant, revision)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	cancel()
	if !m.BindingCurrent(client, grant, revision) {
		return true
	}
	switch resp.StatusCode {
	case http.StatusOK:
		m.mu.Lock()
		if m.BindingRevision == revision {
			m.consecutiveFailures = 0
		}
		m.mu.Unlock()
		var out struct {
			ReclaimRequested bool   `json:"reclaimRequested"`
			ReclaimMode      string `json:"reclaimMode"`
		}
		if json.Unmarshal(body, &out) == nil && out.ReclaimRequested {
			m.requestDemote(out.ReclaimMode)
		}
		m.wakeIfQueued()
		return true
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict:
		slog.Info("desktop: mirror generation rejected — attempting re-adopt",
			"session", m.SessionPath)
		m.requeue(batch)
		return m.retryAdoptOrDemote(client, grant, revision)
	default:
		m.requeue(batch)
		m.mu.Lock()
		if m.BindingRevision == revision {
			m.consecutiveFailures++
		}
		failures := m.consecutiveFailures
		m.mu.Unlock()
		if failures < 3 {
			return true
		}
		return m.retryAdoptOrDemote(client, grant, revision)
	}
}

// retryAdoptOrDemote attempts to re-establish the mirror with fresh serve
// credentials (the serve may have restarted with a new token). If the serve
// already owns the session (reclaim completed or another writer took over),
// demotes this tab to read-only and releases the lease so the remote side
// can proceed. Returns true if re-adopted (caller continues the loop).
// （原注释随走）
func (m *TakeoverMirror) retryAdoptOrDemote(oldClient *http.Client, oldGrant TakeoverGrant, revision uint64) bool {
	if !m.BindingCurrent(oldClient, oldGrant, revision) {
		return true
	}
	conflicted := false
	records := callDiscoverServesForMirror(m.host)
	for _, record := range records {
		if !pathWithinDir(m.SessionPath, config.ProjectSessionDir(record.State.Workspace)) {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, err := TakeoverClient(ctx, m.host, record)
		if err != nil {
			cancel()
			continue
		}
		body, bodyErr := json.Marshal(map[string]string{"sessionPath": m.SessionPath, "writerId": agent.SessionWriterID()})
		if bodyErr != nil {
			cancel()
			continue
		}
		rawURL, urlErr := m.serveURLOf(record.Base, "/adopt")
		if urlErr != nil {
			cancel()
			continue
		}
		resp, respErr := m.serveDoOf(ctx, client, http.MethodPost, rawURL, body)
		cancel()
		if respErr != nil {
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var grant TakeoverGrant
			if json.Unmarshal(respBody, &grant) != nil || grant.MirrorID == "" || grant.ReturnHandoffID == "" || grant.SourceWriterID == "" ||
				grant.TargetWriterID != agent.SessionWriterID() || callSessionRuntimeKey(grant.SessionPath) != callSessionRuntimeKey(m.SessionPath) {
				continue
			}
			// Re-adopted: swap in the fresh client and keep mirroring.
			m.mu.Lock()
			if m.Client == oldClient && m.Grant.MirrorID == oldGrant.MirrorID && m.BindingRevision == revision {
				m.Client = client
				m.Record = record
				m.Grant = grant
				m.BindingRevision++
				m.consecutiveFailures = 0
			}
			m.mu.Unlock()
			slog.Info("desktop: mirror re-adopted with fresh credentials",
				"session", m.SessionPath, "base", record.Base)
			return true
		}
		if resp.StatusCode == http.StatusConflict {
			conflicted = true
			continue
		}
		// Other statuses: try next record.
	}
	if conflicted && m.BindingCurrent(oldClient, oldGrant, revision) {
		slog.Info("desktop: serve holds session — demoting to release lease",
			"session", m.SessionPath)
		m.requestDemote("")
		return false
	}
	// The Serve may be restarting or its state/token files may not have become
	// visible yet. Keep the bounded queue and retry on the next heartbeat.
	slog.Warn("desktop: mirror re-adopt unavailable; retaining local writer and bounded queue",
		"session", m.SessionPath)
	return true
}

func (m *TakeoverMirror) drainQueue() []eventwire.Event {
	m.mu.Lock()
	frames := m.queue.Take(takeoverMirrorMaxQueue)
	m.mu.Unlock()
	return frames
}

func (m *TakeoverMirror) requeue(frames []eventwire.Event) {
	if len(frames) == 0 {
		return
	}
	m.mu.Lock()
	m.queue.Prepend(frames)
	m.mu.Unlock()
}

func (m *TakeoverMirror) wakeIfQueued() {
	m.mu.Lock()
	pending := m.queue.Len() > 0
	m.mu.Unlock()
	if pending {
		select {
		case m.Wake <- struct{}{}:
		default:
		}
	}
}

func (m *TakeoverMirror) flushOnce(ctx context.Context) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.flushOnceLocked(ctx)
}

func (m *TakeoverMirror) flushOnceLocked(ctx context.Context) {
	if m.Returned.Load() {
		return
	}
	client, record, _, grant := m.SnapshotClient()
	if client == nil || grant.MirrorID == "" {
		return
	}
	frames := m.drainQueue()
	if len(frames) == 0 {
		return
	}
	marshal := func(batch []eventwire.Event) ([]byte, error) {
		return json.Marshal(map[string]any{"sessionPath": m.SessionPath, "mirrorId": grant.MirrorID, "frames": batch})
	}
	batch, _, payload, err := eventwire.MarshalMirrorBatch(frames, eventwire.MirrorBatchMaxBytes, marshal)
	if err != nil {
		return
	}
	if len(batch) == 0 {
		return
	}
	rawURL, urlErr := m.serveURLOf(record.Base, "/external/frames")
	if urlErr != nil {
		return
	}
	flushCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resp, err := m.serveDoOf(flushCtx, client, http.MethodPost, rawURL, payload)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

// requestDemote reacts to a remote reclaim: this tab loses speaking rights.
// The demotion itself is passive — flip the tab read-only, release the lease,
// tell the user, and let Serve resume ownership.（原注释随走）
func (m *TakeoverMirror) requestDemote(mode string) {
	if !m.reclaimRequested.CompareAndSwap(false, true) {
		return
	}
	m.emitTakeoverNotice(event.LevelWarn, "session_reclaim_requested",
		"The remote side is taking this session back; this window is now read-only.")
	go m.Demote(mode == handoffModeInterruptLocal)
}

// Demote 是远程 reclaim 的执行体（原 demote；导出供 control fork trigger 行
// `(*TakeoverMirror).Demote` 与根钉测试引用——fork trigger 运行时分类以
// runtime 函数名为锚，类型换名必须随改）。
func (m *TakeoverMirror) Demote(interrupt bool) {
	// Tab IDs rotate on rebuilds and app restarts while a reclaim is in
	// flight; the session path is the stable handle. Without this
	// fallback the demote skipped the read-only flip and the lease
	// release, and the remote reclaim waited on a writer that had
	// already forgotten it was one.（原注释随走）
	tab := callTabByID(m.host, m.tabIDSnapshot())
	if tab == nil {
		tab = callTabHoldingSession(m.host, m.SessionPath)
	}
	var sink *tabcore.TabEventSink
	if tab != nil {
		sink = callTabSink(m.host, tab)
		// Block new submits before waiting for the current turn to drain.
		callSetTabReadOnly(m.host, tab.ID, true)
	}
	m.emitNoticeSink(sink, event.LevelWarn, "session_taken_over_local",
		"This session was taken back by the remote side. This window is a read-only spectator.")
	if interrupt && tab != nil && tab.Ctrl != nil {
		// The remote asked to cancel an in-flight local turn; with the tab
		// read-only the admission gate refuses new input, cancel what is
		// already running so the drain completes quickly.
		tab.Ctrl.Cancel()
	}
	if tab == nil || tab.Ctrl == nil {
		return
	}
	deadline := time.Now().Add(TakeoverHandoffTimeout)
	for callControllerHasActiveRuntimeWork(m.host, tab.Ctrl) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if callControllerHasActiveRuntimeWork(m.host, tab.Ctrl) {
		callSetTabReadOnly(m.host, tab.ID, false)
		return
	}
	if err := tab.Ctrl.Snapshot(); err != nil {
		slog.Warn("desktop: snapshot before returning takeover", "session", m.SessionPath, "err", err)
		callSetTabReadOnly(m.host, tab.ID, false)
		return
	}
	if err := m.ReturnLeaseForDemotion(tab); err != nil {
		callSetTabReadOnly(m.host, tab.ID, false)
		return
	}
	callMarkLocalTakeoverSpectator(m.host, tab)
	m.StopAndFinalize(false)
	m.startSpectate(tab, sink)
}

// ReturnLeaseForDemotion waits for any in-flight sender/re-adoption, then uses
// one stable binding for the reverse reservation and mirror-end. returned is
// published before releasing sendMu, so the forwarding loop cannot issue a
// later request from the retired generation while demote stops and joins it.
// （原注释随走）
func (m *TakeoverMirror) ReturnLeaseForDemotion(tab *tabcore.WorkspaceTab) error {
	if m == nil || tab == nil {
		return fmt.Errorf("takeover return target unavailable")
	}
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	client, record, _, grant := m.SnapshotClient()
	if client == nil || grant.MirrorID == "" || grant.SourceWriterID == "" || grant.ReturnHandoffID == "" {
		return fmt.Errorf("takeover return binding unavailable")
	}
	lease := tab.TakeSessionLease()
	if lease == nil {
		return fmt.Errorf("takeover session lease unavailable")
	}
	if err := lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); err != nil {
		callTabAdoptSessionLeaseViaHost(m.host, tab, lease)
		return err
	}
	m.Returned.Store(true)
	m.mirrorEndLocked(client, record, grant)
	return nil
}

// emitTakeoverNotice surfaces a takeover lifecycle change as a notice frame on
// the tab's event channel (best effort; the sink may not exist yet).
// （原 a.emitTakeoverNotice：仅触 m.mu/m.sink，镜像内聚方法，随迁）
func (m *TakeoverMirror) emitTakeoverNotice(level event.Level, code, text string) {
	m.mu.Lock()
	sink := m.sink
	m.mu.Unlock()
	m.emitNoticeSink(sink, level, code, text)
}

func (m *TakeoverMirror) emitNoticeSink(sink *tabcore.TabEventSink, level event.Level, code, text string) {
	if sink == nil {
		return
	}
	tabID, _ := sink.Binding()
	channel := hostEventChannel(m.host)
	e := event.Event{Kind: event.Notice, Level: level, Code: code, Text: text, SessionPath: m.SessionPath}
	sink.EmitRuntimeEvent(channel, tabcore.ToWireTabWithSubmission(e, tabID, sink.RuntimeEpochSnapshot(), "", 0, sink.SessionGenerationSnapshot()))
}

// MirrorEnd tells Serve the writer is gone so the remote side resumes without
// waiting for the stale-mirror timeout. Best effort.（原注释随走；导出=根测试
// TestTakeoverMirrorRetainsFailedReturnUntilReservationSucceeds 消费）
func (m *TakeoverMirror) MirrorEnd() {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	pending := m.pendingReturn != nil
	m.mu.Unlock()
	if pending {
		return
	}
	client, record, _, grant := m.SnapshotClient()
	if client == nil || grant.MirrorID == "" {
		return
	}
	m.mirrorEndLocked(client, record, grant)
}

func (m *TakeoverMirror) mirrorEndLocked(client *http.Client, record TakeoverServeRecord, grant TakeoverGrant) {
	rawURL, err := m.serveURLOf(record.Base, "/mirror-end")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"sessionPath": m.SessionPath, "mirrorId": grant.MirrorID})
	resp, err := m.serveDoOf(ctx, client, http.MethodPost, rawURL, payload)
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

// stopLoop halts the forwarding goroutine. Idempotent.（原注释随走）
func (m *TakeoverMirror) stopLoop() {
	m.Stopping.Store(true)
	m.stopOnce.Do(func() { close(m.stop) })
	<-m.done
}

// detach removes the mirror from the registry and clears the sink hook.
// （原注释随走；注册表经 m.reg 自摘）
func (m *TakeoverMirror) detach() {
	m.detachOnce.Do(func() {
		if m.reg != nil {
			m.reg.Mu.Lock()
			if m.reg.Mirrors[m.key] == m {
				delete(m.reg.Mirrors, m.key)
			}
			m.reg.Mu.Unlock()
		}
		if sink := m.currentSink(); sink != nil {
			sink.SetTakeoverMirror(nil)
		}
	})
}

// StopAndFinalize stops the forwarding loop and deregisters the mirror; when
// notifyServe is set (the mirror ended without a demotion, e.g. its tab
// closed) Serve is told the writer is gone once it can accept that.
// （原注释随走）
func (m *TakeoverMirror) StopAndFinalize(notifyServe bool) {
	m.stopLoop()
	m.detach()
	if notifyServe {
		m.MirrorEnd()
	}
}

func (m *TakeoverMirror) currentSink() *tabcore.TabEventSink {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sink
}

// startSpectate keeps the demoted tab rendering by streaming Serve's frames
// (the remote side is the writer again) into the tab's event channel. The
// frames are the same wire contract the local reducer already consumes.
// （原注释随走）
func (m *TakeoverMirror) startSpectate(tab *tabcore.WorkspaceTab, sink *tabcore.TabEventSink) {
	client, record, _, _ := m.SnapshotClient()
	if tab == nil || sink == nil || client == nil {
		return
	}
	rawURL, err := m.serveURLOf(record.Base, "/events?all=1")
	if err != nil {
		return
	}
	parent := context.Background()
	if m.host != nil && m.host.Context != nil {
		if c := m.host.Context(); c != nil {
			parent = c
		}
	}
	go func() {
		ctx, cancel := context.WithCancel(parent)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		resp, err := client.Do(req)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return
		}
		canonical := agent.CanonicalSessionPath(m.SessionPath)
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
		for scanner.Scan() {
			select {
			case <-parent.Done():
				return
			default:
			}
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var frame eventwire.Event
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &frame) != nil {
				continue
			}
			if frame.SessionPath != canonical {
				continue
			}
			sink.EmitRuntimeEvent(hostEventChannel(m.host), tabcore.WireEventTab{Event: frame, TabID: m.tabIDSnapshot()})
		}
	}()
}

func (m *TakeoverMirror) tabIDSnapshot() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tabID
}

// ── 宿主 nil 安全回调 ──

func callTabByID(host *TakeoverHost, tabID string) *tabcore.WorkspaceTab {
	if host == nil || host.TabByID == nil {
		return nil
	}
	return host.TabByID(tabID)
}

func callTabHoldingSession(host *TakeoverHost, sessionPath string) *tabcore.WorkspaceTab {
	if host == nil || host.TabHoldingSession == nil {
		return nil
	}
	return host.TabHoldingSession(sessionPath)
}

func callTabSink(host *TakeoverHost, tab *tabcore.WorkspaceTab) *tabcore.TabEventSink {
	if host == nil || host.TabSink == nil {
		return nil
	}
	return host.TabSink(tab)
}

func callSetTabReadOnly(host *TakeoverHost, tabID string, readOnly bool) {
	if host == nil || host.SetTabReadOnly == nil {
		return
	}
	host.SetTabReadOnly(tabID, readOnly)
}

func callTabAdoptSessionLeaseViaHost(host *TakeoverHost, tab *tabcore.WorkspaceTab, lease *agent.SessionLease) {
	if host == nil || host.TabAdoptSessionLease == nil {
		return
	}
	host.TabAdoptSessionLease(tab, lease)
}

// callControllerHasActiveRuntimeWork nil 宿主=false（降级：视为无进行中工作）。
func callControllerHasActiveRuntimeWork(host *TakeoverHost, ctrl control.SessionAPI) bool {
	if host == nil || host.ControllerHasActiveRuntimeWork == nil {
		return false
	}
	return host.ControllerHasActiveRuntimeWork(ctrl)
}

func callMarkLocalTakeoverSpectator(host *TakeoverHost, tab *tabcore.WorkspaceTab) {
	if host == nil || host.MarkLocalTakeoverSpectator == nil {
		return
	}
	host.MarkLocalTakeoverSpectator(tab)
}

func callDiscoverServesForMirror(host *TakeoverHost) []TakeoverServeRecord {
	if host == nil || host.DiscoverServesForMirror == nil {
		return nil
	}
	return host.DiscoverServesForMirror()
}

// hostEventChannel nil 宿主=空串（裸测试降级；sink.EmitRuntimeEvent 仍按原参数形走）。
func hostEventChannel(host *TakeoverHost) string {
	if host == nil {
		return ""
	}
	return host.EventChannel
}
