package session

// session_takeover_mirror_host.go — takeover mirror 宿主调用辅助面（tl2011 D 批纯移动拆分，源 session_takeover_mirror.go）。
// startSpectate/tabIDSnapshot/callTabByID/callTabHoldingSession/callTabSink/callSetTabReadOnly/callTabAdoptSessionLeaseViaHost/callControllerHasActiveRuntimeWork/callMarkLocalTakeoverSpectator/callDiscoverServesForMirror/hostEventChannel。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/eventwire"
)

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
