package session

import (
	"context"
	"net/http"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/remote/bootstrap"
)

// session_takeover_registry.go — tl2011 D 批 takeover 簇（包142 T1：adopt/promote
// 先行段）迁移自根 session_takeover.go / session_takeover_adopt.go /
// session_takeover_promote.go。分层归属=域服务；禁 import 壳与前端类型。
//
// 形态（沿 R1 WakeArbiter 先例）：
//   - 注册表状态对象 TakeoverRegistry（原 App.takeoverMirrors/takeoverAdoptRevisions/
//     serveProbeUntil/serveProbeMu 换代）自有锁随状态走——迁移前方法体即在
//     takeoverMu/serveProbeMu 上取锁，§6-2 铁律针对 App.mu，不适用本件；
//   - 宿主回调面 TakeoverHost（原 m.app *App 直连反转）：serve HTTP 管道 4 +
//     发现场 seam 2 + test seam 2 + tab 表面 8 + 生命周期 2 + adopt 缝 2，
//     装配点=main 侧 (a *App) takeoverHost()（takeover_hooks_wiring.go），
//     App.mu 锁获取点全部留 main 壳；
//   - tab 接管三态谓词显式参数化（registered 由 main 壳在其锁内装配）。
//
// nil 语义：生产恒装（NewApp 装配）；包内裸测试未装配=无宿主降级跳过
// （tl2010e sink-hook 先例）——TabLive nil=视为活（避免误停镜像）、test seam
// hook nil=跳过、serve 管道 nil=按错误返回（调用方走既有失败路径）。

// TakeoverServeRecord 描述一台本机常驻 serve（发现自 <Reasonix home>/remote
// 下的状态文件）。原 takeoverServeRecord，字段随迁出包导出（tl2010e 先例）。
type TakeoverServeRecord struct {
	Slug  string
	State bootstrap.ServeState
	Base  string
	Token string
}

// TakeoverGrant 是 serve /handoff、/adopt 授予的镜像/交接凭据（原 takeoverGrant）。
type TakeoverGrant struct {
	SessionPath     string `json:"sessionPath"`
	MirrorID        string `json:"mirrorId"`
	HandoffID       string `json:"handoffId,omitempty"`
	ReturnHandoffID string `json:"returnHandoffId"`
	SourceWriterID  string `json:"sourceWriterId"`
	TargetWriterID  string `json:"targetWriterId"`
	Status          string `json:"status"`
}

// SessionTakeoverView 是接管确认弹窗的取数面（原 SessionTakeoverView，wails
// wire 类型；main 侧别名保绑定签名）。
type SessionTakeoverView struct {
	Available      bool   `json:"available"`
	Reason         string `json:"reason,omitempty"`
	SessionPath    string `json:"sessionPath,omitempty"`
	Holder         string `json:"holder,omitempty"` // serve | external | other | free
	RemoteAttached bool   `json:"remoteAttached"`
	Running        bool   `json:"running"`
	Mirrored       bool   `json:"mirrored"`
	HolderPID      int    `json:"holderPid,omitempty"`
	HolderHost     string `json:"holderHost,omitempty"`
}

// TakeoverHandoffTimeout bounds the drain window for a wait-mode takeover.
// 原 takeoverHandoffTimeout，值语义原样（5m）。
const TakeoverHandoffTimeout = 5 * time.Minute

// TakeoverAdoptFence 是直开本地会话被 serve 收养的提交栅栏（原 takeoverAdoptFence）：
// begin 装配 tab/sink/epoch 快照并领取递增修订号，commit 仅在全部仍然当前时发布。
type TakeoverAdoptFence struct {
	Tab      *tabcore.WorkspaceTab
	Sink     *tabcore.TabEventSink
	Epoch    string
	Revision uint64
}

// TakeoverTabState 是租约受阻 tab 的接管三态（原 takeoverTabState）。
type TakeoverTabState uint8

const (
	TakeoverTabUnavailable TakeoverTabState = iota
	TakeoverTabStartupBlocked
	TakeoverTabLocalSpectator
)

// TakeoverTabStateOf 是三态谓词本体（原 takeoverTabStateLocked）。registered=
// 「该 tab 仍在 tab 注册表中」（原 a.tabs[tab.ID] == tab）——注册表成员查询是
// App.mu 纪律面，由 main 壳在其锁内装配传入；调用方须已持有相应锁（原 Locked
// 契约随符号走）。
func TakeoverTabStateOf(tab *tabcore.WorkspaceTab, registered bool) TakeoverTabState {
	if !registered || tab == nil || tab.Removed {
		return TakeoverTabUnavailable
	}
	if tab.Ctrl == nil && tab.StartupErrLeaseHeld {
		return TakeoverTabStartupBlocked
	}
	if tab.Ctrl != nil && tab.ReadOnly && tab.Takeover.Spectator {
		return TakeoverTabLocalSpectator
	}
	return TakeoverTabUnavailable
}

// TakeoverHost 是镜像子系统对宿主（main App）的回调面。字段分五组：
type TakeoverHost struct {
	// serve HTTP 管道（main remote_listing.go 原语；remote 域所有，不改）。
	ServeURL       func(base, path string) string
	ServeDo        func(ctx context.Context, client *http.Client, method, url string, body []byte) (*http.Response, error)
	NewServeClient func(base string) (*http.Client, error)
	ServeHandshake func(ctx context.Context, client *http.Client, base, token string) error
	// serve 发现场：main 侧 seam var（discoverLocalTakeoverServesForAdopt/Mirror）
	// 的调用时读取闭包——测试替换 seam 即时生效。
	DiscoverServesForAdopt  func() []TakeoverServeRecord
	DiscoverServesForMirror func() []TakeoverServeRecord
	// test seam 钩子（main 侧 var；生产恒 nil=跳过）。
	AfterGrantHook      func()
	AfterAdoptGrantHook func()
	// adopt 栅栏缝：begin/commit 是 App.mu/runtimeRebuildMu 锁纪律面，留 main
	// 壳（锁获取点留 main，§6-2），包内 adopt 协议体经此回调。
	BeginAdopt  func(tabID, sessionPath, key string) (TakeoverAdoptFence, bool)
	CommitAdopt func(fence TakeoverAdoptFence, key, tabID, sessionPath string, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) bool
	// tab 表面（App.mu 锁纪律留 main；TabSink 在 main 壳 RLock 内取）。
	TabLive                        func(sessionPath string) bool
	TabByID                        func(tabID string) *tabcore.WorkspaceTab
	TabHoldingSession              func(sessionPath string) *tabcore.WorkspaceTab
	TabSink                        func(tab *tabcore.WorkspaceTab) *tabcore.TabEventSink
	SetTabReadOnly                 func(tabID string, readOnly bool)
	TabAdoptSessionLease           func(tab *tabcore.WorkspaceTab, lease *agent.SessionLease)
	ControllerHasActiveRuntimeWork func(ctrl control.SessionAPI) bool
	MarkLocalTakeoverSpectator     func(tab *tabcore.WorkspaceTab)
	AttachTakeoverMirror           func(tabID, sessionPath string)
	// app 生命周期面。
	Context      func() context.Context
	EventChannel string
}

// callTabLive 返回「镜像的会话是否仍有活桌面 runtime」。nil 宿主=视为活
// （生产恒装；裸测试降级=不误停镜像）。
func callTabLive(host *TakeoverHost, sessionPath string) bool {
	if host == nil || host.TabLive == nil {
		return true
	}
	return host.TabLive(sessionPath)
}

// TakeoverRegistry 是接管镜像注册表（原 App.takeoverMirrors + takeoverAdoptRevisions
// + serveProbeUntil/serveProbeMu 换代；R1 WakeArbiter 形态：字段导出+自有锁随状态走）。
type TakeoverRegistry struct {
	Mu             sync.Mutex
	Mirrors        map[string]*TakeoverMirror
	AdoptRevisions map[string]uint64
	ServeProbes    ServeProbeBackoff
}

// NewTakeoverRegistry 组装注册表（NewApp 装配点；包内裸测试亦可独立组装）。
func NewTakeoverRegistry() *TakeoverRegistry {
	return &TakeoverRegistry{
		Mirrors:        map[string]*TakeoverMirror{},
		AdoptRevisions: map[string]uint64{},
	}
}

// MirrorForKey 查注册表（原 takeoverMirrorForKey）。
func (r *TakeoverRegistry) MirrorForKey(key string) *TakeoverMirror {
	// nil 注册表容忍（R1 wake==nil 同款）：&App{} 字面量测试实例无注册表，
	// 旧 nil map 读=零值，此处保形返回 nil。
	if r == nil || key == "" {
		return nil
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return r.Mirrors[key]
}

// SnapshotMirrors 快照全部镜像（原 snapshotTakeoverMirrors）。
func (r *TakeoverRegistry) SnapshotMirrors() []*TakeoverMirror {
	if r == nil {
		return nil
	}
	r.Mu.Lock()
	mirrors := make([]*TakeoverMirror, 0, len(r.Mirrors))
	for _, m := range r.Mirrors {
		mirrors = append(mirrors, m)
	}
	r.Mu.Unlock()
	return mirrors
}

// StopAllMirrors halts every mirror's forwarding loop. The registry entries
// stay: EndAllMirrors still needs them after controller teardown has released
// the leases to tell Serve the writers are gone.（原 stopTakeoverMirrors 注释随走）
func (r *TakeoverRegistry) StopAllMirrors() {
	for _, m := range r.SnapshotMirrors() {
		m.stopLoop()
	}
}

// EndAllMirrors is the shutdown epilogue: every lease is released by now, so
// Serve's mirror-end immediately hands the sessions back to their remote tabs
// instead of waiting out the stale-mirror timeout.（原 endTakeoverMirrors 注释随走）
func (r *TakeoverRegistry) EndAllMirrors() {
	for _, m := range r.SnapshotMirrors() {
		if m.finalizePendingReturn() {
			m.MirrorEnd()
		}
		m.detach()
	}
}

// BeginAdoptReservation 是 beginTakeoverAdopt 的注册表半段：占用检查+递增修订号
// 领取（原 takeoverMu 半段，逐字换锁）。main 壳已完成 tab/sink/epoch 快照装配。
func (r *TakeoverRegistry) BeginAdoptReservation(key string, fence TakeoverAdoptFence) (TakeoverAdoptFence, bool) {
	// nil 注册表=无宿主降级拒绝（&App{} 测试实例；旧代码懒初始化后可走通，
	// 但零值 App 上收养本就无生命周期管理，拒绝=安全降级）。
	if r == nil {
		return TakeoverAdoptFence{}, false
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.Mirrors[key] != nil {
		return TakeoverAdoptFence{}, false
	}
	if r.AdoptRevisions == nil {
		r.AdoptRevisions = map[string]uint64{}
	}
	fence.Revision = r.AdoptRevisions[key] + 1
	r.AdoptRevisions[key] = fence.Revision
	return fence, true
}

// DropAdoptReservation 是 adopt 协议体的 defer 清理（原 adoptSessionFromLocalServeOnce
// 的 defer 块）：协议未走到 commit 时回收本次修订号。
func (r *TakeoverRegistry) DropAdoptReservation(key string, revision uint64) {
	if r == nil {
		return
	}
	r.Mu.Lock()
	if r.AdoptRevisions[key] == revision && r.Mirrors[key] == nil {
		delete(r.AdoptRevisions, key)
	}
	r.Mu.Unlock()
}

// CommitAdoptPublish 是 commitTakeoverAdopt 的注册表半段（原 takeoverMu 半段逐字
// 换锁）：仅当修订号仍为栅栏所领、且无同键镜像时注册新镜像，挂上 sink 并起转发
// goroutine。调用方（main 壳）已持 runtimeRebuildMu 并完成 tab/epoch 校验——
// runtimeRebuildMu 关闭「校验到挂载」的最后一隙（原注释随走）。
func CommitAdoptPublish(reg *TakeoverRegistry, host *TakeoverHost, fence TakeoverAdoptFence, key, tabID, sessionPath string, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) bool {
	if reg == nil {
		return false
	}
	m := newTakeoverMirror(host, reg, key, tabID, sessionPath, fence.Sink, record, client, grant)
	reg.Mu.Lock()
	currentRevision := reg.AdoptRevisions[key]
	if currentRevision != fence.Revision || reg.Mirrors[key] != nil {
		reg.Mu.Unlock()
		return false
	}
	if reg.Mirrors == nil {
		reg.Mirrors = map[string]*TakeoverMirror{}
	}
	reg.Mirrors[key] = m
	delete(reg.AdoptRevisions, key)
	reg.Mu.Unlock()
	fence.Sink.SetTakeoverMirror(m)
	go m.run(client, record)
	return true
}

// RegisterTakeoverMirror 注册（或换绑）会话镜像（原 registerTakeoverMirror 逐字
// 换锁+host 回调）。末尾经 host.AttachTakeoverMirror 回 main 壳完成 sink 对接。
func RegisterTakeoverMirror(reg *TakeoverRegistry, host *TakeoverHost, key, tabID, sessionPath string, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) {
	// nil 注册表=降级跳过（&App{} 测试实例；旧代码懒初始化 map，零值 App 上
	// 注册的镜像无 shutdown 链，保留=孤儿 goroutine，跳过=安全降级）。
	if reg == nil || key == "" {
		return
	}
	var m *TakeoverMirror
	for {
		reg.Mu.Lock()
		m = reg.Mirrors[key]
		if m == nil || m.Returned.Load() || m.Stopping.Load() {
			m = newTakeoverMirror(host, reg, key, tabID, sessionPath, nil, record, client, grant)
			reg.Mirrors[key] = m
			reg.Mu.Unlock()
			go m.run(client, record)
			break
		}
		reg.Mu.Unlock()
		m.sendMu.Lock()
		reg.Mu.Lock()
		current := reg.Mirrors[key] == m
		reg.Mu.Unlock()
		if !current || m.Returned.Load() || m.Stopping.Load() {
			m.sendMu.Unlock()
			continue
		}
		m.mu.Lock()
		m.tabID = tabID
		m.Record = record
		m.Client = client
		m.Grant = grant
		m.BindingRevision++
		m.consecutiveFailures = 0
		m.mu.Unlock()
		m.sendMu.Unlock()
		break
	}
	callAttachTakeoverMirror(host, tabID, sessionPath)
}

// callAttachTakeoverMirror nil 安全回调（main 壳 attachTakeoverMirror）。
func callAttachTakeoverMirror(host *TakeoverHost, tabID, sessionPath string) {
	if host == nil || host.AttachTakeoverMirror == nil {
		return
	}
	host.AttachTakeoverMirror(tabID, sessionPath)
}

// AttachTakeoverMirror 是 attachTakeoverMirror 的域半段（原注册表查询+镜像字段
// 换绑半段，逐字换锁）：把 tab 的当前 sink 指向其镜像。sink 快照由 main 壳在其
// RLock 内装配后传入——「 Called after every successful (re)bind so a deferred
// rebuild or a later session switch keeps the wiring true.」（原注释随走）
func AttachTakeoverMirror(reg *TakeoverRegistry, key, tabID string, sink *tabcore.TabEventSink) {
	// nil 注册表=降级跳过（&App{} 测试实例的启动发布路径——
	// TestDeleteSessionClearsRemovedRuntimeSessionPath 实测判例：旧 nil map
	// 读=no-op，此处保形）。
	if reg == nil || key == "" {
		return
	}
	reg.Mu.Lock()
	m := reg.Mirrors[key]
	reg.Mu.Unlock()
	if m == nil || sink == nil {
		return
	}
	m.mu.Lock()
	m.tabID = tabID
	m.sink = sink
	m.mu.Unlock()
	sink.SetTakeoverMirror(m)
}

// ServeProbeBackoff 抑制握手刚失败的 serve 探测（原 App.serveProbeUntil/
// serveProbeMu 换代）——typically a token file rotated by a later bootstrap - so
// a polling loop cannot hammer it with failed logins.（原注释随走）
type ServeProbeBackoff struct {
	Mu    sync.Mutex
	Until map[string]time.Time
}

// ServeProbeBackoffWindow 原 serveProbeBackoffWindow，值语义原样（60s）。
const ServeProbeBackoffWindow = 60 * time.Second

// Fresh 过滤仍处退避窗内的 serve（原 serveProbesFresh 逐字换锁）。
func (p *ServeProbeBackoff) Fresh(records []TakeoverServeRecord) []TakeoverServeRecord {
	if p == nil {
		return records
	}
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if p.Until == nil {
		return records
	}
	now := time.Now()
	out := records[:0]
	for _, record := range records {
		if until := p.Until[record.Base]; until.After(now) {
			continue
		}
		out = append(out, record)
	}
	return out
}

// NoteFailure 登记一次握手失败、开启退避窗（原 noteServeProbeFailure 逐字换锁）。
func (p *ServeProbeBackoff) NoteFailure(base string) {
	if p == nil {
		return
	}
	p.Mu.Lock()
	if p.Until == nil {
		p.Until = map[string]time.Time{}
	}
	p.Until[base] = time.Now().Add(ServeProbeBackoffWindow)
	p.Mu.Unlock()
}
