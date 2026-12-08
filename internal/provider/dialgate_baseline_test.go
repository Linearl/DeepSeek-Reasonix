package provider

// 任务 tl1327 ③④ 连接复用基线实测（tl2110 确定性改造）。
// 同一负载（10 顺序请求 + 2 波×8 并发突发 = 26 请求）下对比三种 transport
// 形态的新建 TCP 连接数（本地 httptest 服务，计数在拨号门内侧的真实拨号）：
//
//	default — tl1327 之前：net/http 默认池（MaxIdleConnsPerHost=2）
//	tuned   — tl1327 ③：显式设置 ChatMaxIdleConnsPerHost=8
//	gated   — tl1327 ①②③ 完整形态：从默认池出发交 GateHTTPClient 调优 + 进程拨号门
//
// 确定性保证（tl2110 修复原用例两重缺陷）：
//  1. 原用例 tuned 分支漏设 tr.MaxIdleConnsPerHost=ChatMaxIdleConnsPerHost，导致
//     tuned 实为第二个 default（均=2），基线单跑 5/5 必败。
//  2. 原用例回环 handler 零阻塞且靠 time.Sleep(20ms) 等回池，满载下并发度与回池
//     窗口均受调度支配。现由服务端 waveBarrier 钉死每波 8 请求真实同时在途；
//     net/http 的 bodyEOFSignal(eofc) 同步确保 io.Copy 返回前 tryPutIdleConn 已完成，
//     配合 httptrace.ClientTrace.PutIdleConn 直接观测空闲池接受/驱逐计数，并由
//     dialGateForTest 隔离进程拨号门，全程零 sleep。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/netclient"
)

const (
	baselineSeqRequests = 10
	baselineBurstWaves  = 2
	baselineBurstWidth  = ChatMaxIdleConnsPerHost
	baselineWaveTimeout = 15 * time.Second
)

// waveBarrier holds a burst wave of width concurrent requests inside the test
// server until all width requests are simultaneously in-flight, then releases
// them together. This forces the client transport to hold width live TCP
// connections at once instead of letting fast loopback completions serialize.
type waveBarrier struct {
	mu      sync.Mutex
	width   int
	arrived int
	release chan struct{}
	aborted chan struct{}
}

func newWaveBarrier(width int) *waveBarrier {
	return &waveBarrier{
		width:   width,
		release: make(chan struct{}),
		aborted: make(chan struct{}),
	}
}

func (b *waveBarrier) wait(ctx context.Context) error {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.width {
		close(b.release)
	}
	b.mu.Unlock()

	select {
	case <-b.release:
		return nil
	case <-b.aborted:
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (b *waveBarrier) abort() {
	b.mu.Lock()
	select {
	case <-b.aborted:
	default:
		close(b.aborted)
	}
	b.mu.Unlock()
}

type baselineServer struct {
	srv     *httptest.Server
	barrier atomic.Pointer[waveBarrier]
}

func newBaselineServer(t *testing.T) *baselineServer {
	t.Helper()
	bs := &baselineServer{}
	bs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/burst" {
			if b := bs.barrier.Load(); b != nil {
				if err := b.wait(r.Context()); err != nil {
					http.Error(w, "burst aborted", http.StatusServiceUnavailable)
					return
				}
			}
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(func() {
		if b := bs.barrier.Load(); b != nil {
			b.abort()
		}
		bs.srv.Close()
	})
	return bs
}

type baselineClientSpec struct {
	name              string
	maxIdlePerHost    int  // 0 = keep net/http default (2); >0 = set explicitly before optional GateHTTPClient
	gate              bool // true = apply GateHTTPClient(client)
	disableKeepAlives bool
	afterGate         func(*http.Transport) // optional fault-injection hook for negative dual tests
}

func buildBaselineClient(t *testing.T, spec baselineClientSpec) (*http.Client, *http.Transport, *atomic.Int64) {
	t.Helper()
	tr, err := netclient.NewTransport(netclient.ProxySpec{Mode: netclient.ModeOff}, netclient.TransportOptions{
		DialTimeout: 5 * time.Second, KeepAlive: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("%s: transport: %v", spec.name, err)
	}
	if spec.maxIdlePerHost > 0 {
		tr.MaxIdleConnsPerHost = spec.maxIdlePerHost
	}
	if spec.disableKeepAlives {
		tr.DisableKeepAlives = true
	}
	dials := &atomic.Int64{}
	inner := tr.DialContext
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return inner(ctx, network, addr)
	}
	client := &http.Client{Transport: tr}
	if spec.gate {
		GateHTTPClient(client)
	}
	if spec.afterGate != nil {
		spec.afterGate(tr)
	}
	t.Cleanup(client.CloseIdleConnections)
	return client, tr, dials
}

func measureBaselineShape(t *testing.T, bs *baselineServer, spec baselineClientSpec) baselineShape {
	t.Helper()
	client, tr, dials := buildBaselineClient(t, spec)
	defer client.CloseIdleConnections()

	var putAccepted, putRejected atomic.Int64
	doReq := func(ctx context.Context, path string) error {
		trace := &httptrace.ClientTrace{
			PutIdleConn: func(err error) {
				if err == nil {
					putAccepted.Add(1)
				} else {
					putRejected.Add(1)
				}
			},
		}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, bs.srv.URL+path, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(io.Discard, resp.Body)
		closeErr := resp.Body.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}

	res := baselineShape{
		name:           spec.name,
		maxIdlePerHost: tr.MaxIdleConnsPerHost,
		requests:       baselineSeqRequests + baselineBurstWaves*baselineBurstWidth,
	}

	// 顺序段：10 次顺序请求，验证基础 keep-alive 单连接复用。
	// Go net/http 的 bodyEOFSignal 在 io.Copy 读至 EOF 时会同步等待 readLoop
	// 完成 tryPutIdleConn（见 net/http/transport.go eofc），无需 sleep。
	mark := dials.Load()
	seqCtx, cancelSeq := context.WithTimeout(context.Background(), baselineWaveTimeout)
	defer cancelSeq()
	for i := 0; i < baselineSeqRequests; i++ {
		if err := doReq(seqCtx, "/seq"); err != nil {
			t.Fatalf("%s sequential[%d]: %v", spec.name, i, err)
		}
	}
	res.sequential = dials.Load() - mark

	// 突发段×2：每波并发 8 个请求，由服务端 waveBarrier 确保 8 条连接真正同时在途。
	burstMark := dials.Load()
	for wave := 0; wave < baselineBurstWaves; wave++ {
		waveMark := dials.Load()
		b := newWaveBarrier(baselineBurstWidth)
		bs.barrier.Store(b)
		waveCtx, cancelWave := context.WithTimeout(context.Background(), baselineWaveTimeout)

		errCh := make(chan error, baselineBurstWidth)
		var wg sync.WaitGroup
		for i := 0; i < baselineBurstWidth; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := doReq(waveCtx, "/burst"); err != nil {
					errCh <- err
					cancelWave()
					b.abort()
				}
			}()
		}
		wg.Wait()
		b.abort()
		cancelWave()
		bs.barrier.Store(nil)
		close(errCh)

		var errs []error
		for err := range errCh {
			errs = append(errs, err)
		}
		if len(errs) > 0 {
			t.Fatalf("%s burst[%d]: %v", spec.name, wave, errors.Join(errs...))
		}
		waveDials := dials.Load() - waveMark
		if wave == 0 {
			res.burst1 = waveDials
		} else {
			res.burst2 = waveDials
		}
	}
	res.bursts = dials.Load() - burstMark
	res.dials = dials.Load()
	res.putIdleAccepted = putAccepted.Load()
	res.putIdleRejected = putRejected.Load()
	return res
}

func validateConnectionReuseBaseline(def, tun, gat baselineShape, snap DialGateSnapshot) error {
	if def.maxIdlePerHost != 0 && def.maxIdlePerHost != http.DefaultMaxIdleConnsPerHost {
		return fmt.Errorf("default transport MaxIdleConnsPerHost=%d, want 0 or %d", def.maxIdlePerHost, http.DefaultMaxIdleConnsPerHost)
	}
	if tun.maxIdlePerHost != ChatMaxIdleConnsPerHost {
		return fmt.Errorf("tuned transport MaxIdleConnsPerHost=%d, want %d", tun.maxIdlePerHost, ChatMaxIdleConnsPerHost)
	}
	if gat.maxIdlePerHost != ChatMaxIdleConnsPerHost {
		return fmt.Errorf("gated transport MaxIdleConnsPerHost=%d, want %d (GateHTTPClient must raise pool limit)", gat.maxIdlePerHost, ChatMaxIdleConnsPerHost)
	}
	if def.sequential != 1 || tun.sequential != 1 || gat.sequential != 1 {
		return fmt.Errorf("sequential keep-alive must reuse one connection: default=%d tuned=%d gated=%d", def.sequential, tun.sequential, gat.sequential)
	}

	minDefaultEvicted := int64(baselineBurstWidth - http.DefaultMaxIdleConnsPerHost)
	if def.burst2 < minDefaultEvicted {
		return fmt.Errorf("default burst2 dials=%d, want >=%d (baseline workload must saturate default idle cap=%d)", def.burst2, minDefaultEvicted, http.DefaultMaxIdleConnsPerHost)
	}
	if def.putIdleRejected < minDefaultEvicted {
		return fmt.Errorf("default PutIdleConn rejected=%d, want >=%d (default pool must evict excess burst conns)", def.putIdleRejected, minDefaultEvicted)
	}

	if tun.dials >= def.dials {
		return fmt.Errorf("tuned pool must dial strictly less than default: %d vs %d", tun.dials, def.dials)
	}
	if gat.dials >= def.dials {
		return fmt.Errorf("gated pool must dial strictly less than default: %d vs %d", gat.dials, def.dials)
	}

	if tun.putIdleRejected != 0 {
		return fmt.Errorf("tuned pool evicted %d idle conns, want 0 (MaxIdleConnsPerHost=%d)", tun.putIdleRejected, ChatMaxIdleConnsPerHost)
	}
	if gat.putIdleRejected != 0 {
		return fmt.Errorf("gated pool evicted %d idle conns, want 0 (MaxIdleConnsPerHost=%d)", gat.putIdleRejected, ChatMaxIdleConnsPerHost)
	}
	if tun.putIdleAccepted < int64(baselineBurstWidth) {
		return fmt.Errorf("tuned PutIdleConn accepted=%d, want >=%d (idle pool not populated)", tun.putIdleAccepted, baselineBurstWidth)
	}
	if gat.putIdleAccepted < int64(baselineBurstWidth) {
		return fmt.Errorf("gated PutIdleConn accepted=%d, want >=%d (idle pool not populated)", gat.putIdleAccepted, baselineBurstWidth)
	}

	// 理想值为 burst1=7, burst2=0, bursts=7；容许最多 1 条 Go net/http 内部
	// maxWriteWaitBeforeConnReuse(50ms) 极端调度抖动，同时上方 putIdleRejected==0
	// 精确钉死空闲池容量不退化。
	if tun.burst2 > 1 {
		return fmt.Errorf("tuned burst2 dials=%d, want <=1 (second burst should reuse warm pool)", tun.burst2)
	}
	if gat.burst2 > 1 {
		return fmt.Errorf("gated burst2 dials=%d, want <=1 (gate must not break reuse)", gat.burst2)
	}
	if tun.bursts > int64(baselineBurstWidth) {
		return fmt.Errorf("tuned burst dials=%d, want <=%d", tun.bursts, baselineBurstWidth)
	}
	if gat.bursts > int64(baselineBurstWidth) {
		return fmt.Errorf("gated burst dials=%d, want <=%d", gat.bursts, baselineBurstWidth)
	}

	if snap.PeakInFlight < 1 {
		return fmt.Errorf("gated peak in-flight=%d, want >=1 (dials must traverse process dial gate)", snap.PeakInFlight)
	}
	if snap.PeakInFlight > DefaultDialGateConcurrent {
		return fmt.Errorf("gated peak in-flight=%d exceed budget %d", snap.PeakInFlight, DefaultDialGateConcurrent)
	}
	if snap.InFlight != 0 {
		return fmt.Errorf("gated in-flight=%d after completion, want 0 (slot leak)", snap.InFlight)
	}
	return nil
}

func TestConnectionReuseBaseline(t *testing.T) {
	// 隔离进程拨号门，防止同包其它测试的历史峰值或熔断状态串扰。
	_, restoreGate := dialGateForTest(DialGateSettings{}, nil)
	defer restoreGate()

	bs := newBaselineServer(t)

	def := measureBaselineShape(t, bs, baselineClientSpec{
		name:           "default(MaxIdleConnsPerHost=2,tl1327前)",
		maxIdlePerHost: 0,
		gate:           false,
	})
	tun := measureBaselineShape(t, bs, baselineClientSpec{
		name:           "tuned(ChatMaxIdleConnsPerHost=8)",
		maxIdlePerHost: ChatMaxIdleConnsPerHost,
		gate:           false,
	})
	// gated 从默认池（maxIdlePerHost=0）出发，由 GateHTTPClient 自身完成调优与装门。
	gat := measureBaselineShape(t, bs, baselineClientSpec{
		name:           "gated(tuned+拨号门)",
		maxIdlePerHost: 0,
		gate:           true,
	})

	for _, r := range []baselineShape{def, tun, gat} {
		t.Logf("基线[%s]: 新建连接=%d/请求=%d (新建率=%.0f%%) | 顺序=%d 突发1=%d 突发2=%d 突发合计=%d | 回池接受=%d 驱逐=%d",
			r.name, r.dials, r.requests, 100*float64(r.dials)/float64(r.requests),
			r.sequential, r.burst1, r.burst2, r.bursts, r.putIdleAccepted, r.putIdleRejected)
	}

	snap := DialGateSnapshotNow()
	if err := validateConnectionReuseBaseline(def, tun, gat, snap); err != nil {
		t.Fatal(err)
	}
}

// TestConnectionReuseBaselineDetectsBrokenReuse 是 tl2110 的「破坏即红」对偶用例：
// 人工构造四类真实复用/接线退化（真实回环连接，非 mock 读数），验证改造后的
// 基线断言不会因为去竞速而变钝，能够确定性地抓住每一类真实破坏。
func TestConnectionReuseBaselineDetectsBrokenReuse(t *testing.T) {
	bs := newBaselineServer(t)
	healthyDef := measureBaselineShape(t, bs, baselineClientSpec{
		name:           "default",
		maxIdlePerHost: 0,
		gate:           false,
	})
	healthyTun := measureBaselineShape(t, bs, baselineClientSpec{
		name:           "tuned",
		maxIdlePerHost: ChatMaxIdleConnsPerHost,
		gate:           false,
	})

	t.Run("tuned_missing_pool_tuning", func(t *testing.T) {
		_, restore := dialGateForTest(DialGateSettings{}, nil)
		defer restore()
		brokenTun := measureBaselineShape(t, bs, baselineClientSpec{
			name:           "broken-tuned(default-cap=2)",
			maxIdlePerHost: 0,
			gate:           false,
		})
		healthyGat := measureBaselineShape(t, bs, baselineClientSpec{
			name:           "gated",
			maxIdlePerHost: 0,
			gate:           true,
		})
		snap := DialGateSnapshotNow()
		if err := validateConnectionReuseBaseline(healthyDef, brokenTun, healthyGat, snap); err == nil {
			t.Fatalf("expected failure when tuned lacks MaxIdleConnsPerHost=%d, got nil (brokenTun=%+v)", ChatMaxIdleConnsPerHost, brokenTun)
		}
		// 即使跳过字段检查，真实回环拨号与驱逐读数本身也必须触发失败。
		spoofed := brokenTun
		spoofed.maxIdlePerHost = ChatMaxIdleConnsPerHost
		if err := validateConnectionReuseBaseline(healthyDef, spoofed, healthyGat, snap); err == nil {
			t.Fatalf("expected wire-level reuse failure when tuned pool stays at default=2, got nil (brokenTun=%+v)", brokenTun)
		}
	})

	t.Run("gated_missing_pool_tuning", func(t *testing.T) {
		_, restore := dialGateForTest(DialGateSettings{}, nil)
		defer restore()
		brokenGat := measureBaselineShape(t, bs, baselineClientSpec{
			name:           "broken-gated(pool-reset-to-2)",
			maxIdlePerHost: 0,
			gate:           true,
			afterGate:      func(tr *http.Transport) { tr.MaxIdleConnsPerHost = 0 },
		})
		snap := DialGateSnapshotNow()
		if err := validateConnectionReuseBaseline(healthyDef, healthyTun, brokenGat, snap); err == nil {
			t.Fatalf("expected failure when GateHTTPClient fails to raise MaxIdleConnsPerHost, got nil (brokenGat=%+v)", brokenGat)
		}
		spoofed := brokenGat
		spoofed.maxIdlePerHost = ChatMaxIdleConnsPerHost
		if err := validateConnectionReuseBaseline(healthyDef, healthyTun, spoofed, snap); err == nil {
			t.Fatalf("expected wire-level reuse failure when gated pool stays at default=2, got nil (brokenGat=%+v)", brokenGat)
		}
	})

	t.Run("keepalive_disabled", func(t *testing.T) {
		_, restore := dialGateForTest(DialGateSettings{}, nil)
		defer restore()
		brokenGat := measureBaselineShape(t, bs, baselineClientSpec{
			name:              "broken-gated(keepalive-off)",
			maxIdlePerHost:    0,
			gate:              true,
			disableKeepAlives: true,
		})
		snap := DialGateSnapshotNow()
		if brokenGat.sequential != baselineSeqRequests {
			t.Fatalf("expected DisableKeepAlives to dial every sequential request (%d), got %d", baselineSeqRequests, brokenGat.sequential)
		}
		if err := validateConnectionReuseBaseline(healthyDef, healthyTun, brokenGat, snap); err == nil {
			t.Fatalf("expected failure when keep-alive is disabled, got nil (brokenGat=%+v)", brokenGat)
		}
	})

	t.Run("dial_gate_bypassed", func(t *testing.T) {
		_, restore := dialGateForTest(DialGateSettings{}, nil)
		defer restore()
		ungated := measureBaselineShape(t, bs, baselineClientSpec{
			name:           "broken-gated(gate-bypassed)",
			maxIdlePerHost: ChatMaxIdleConnsPerHost,
			gate:           false,
		})
		snap := DialGateSnapshotNow()
		if snap.PeakInFlight != 0 {
			t.Fatalf("expected isolated gate PeakInFlight=0 when gate bypassed, got %d", snap.PeakInFlight)
		}
		if err := validateConnectionReuseBaseline(healthyDef, healthyTun, ungated, snap); err == nil {
			t.Fatalf("expected failure when gated shape bypasses process dial gate, got nil (snap=%+v)", snap)
		}
	})
}

type baselineShape struct {
	name            string
	maxIdlePerHost  int
	dials           int64
	requests        int
	sequential      int64
	burst1          int64
	burst2          int64
	bursts          int64
	putIdleAccepted int64
	putIdleRejected int64
}
