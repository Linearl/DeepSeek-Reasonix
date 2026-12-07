package desktopremote

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/event"
)

// pump.go — tl2083 波3 批4：SSE 事件泵自 main（binds_remote.go）迁入。
// 泵体只做帧转发与代际守恒；main 侧能力经 Hooks 回壳：runtime_state 帧接纳
// （AcceptRemoteRuntimeFrame——sync/emit 编排链留 main）、takeover 通知后的
// 所有权复探（ProbeSpectatorOwnership）、泵亡重附（ReattachTab）、panic 归集
// （PanicSink）。事件恒经 OnRemoteEvent hook 回 main（W2 红线）。

// RemoteTabPump forwards Serve events for one tab generation. Cancellation,
// generation replacement and stream death all exit without touching newer
// generations; a dead stream reattaches only when this pump is still current.
func (r *Registry) RemoteTabPump(ctx context.Context, tabID string, gen uint64, opened chan<- error) {
	signalOpened := func(err error) {
		if opened == nil {
			return
		}
		select {
		case opened <- err:
		default:
		}
		opened = nil
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	var client *http.Client
	var base string
	if tab != nil && tab.Gen == gen {
		client, base = tab.Client, tab.Base
	}
	r.Mu.Unlock()
	if client == nil || base == "" {
		if opened != nil {
			opened <- fmt.Errorf("remote tab %q event stream was retired before opening", tabID)
		}
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ServeURL(base, "/events?all=1"), nil)
	if err != nil {
		signalOpened(err)
		r.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		return
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		signalOpened(err)
		if ctx.Err() == nil {
			log.Printf("[remote] remoteTabPump: /events DO-FAILED tab=%s err=%v", tabID, err)
			r.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("serve /events: status %d", resp.StatusCode)
		signalOpened(err)
		log.Printf("[remote] remoteTabPump: /events BAD-STATUS tab=%s status=%d", tabID, resp.StatusCode)
		r.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		return
	}
	signalOpened(nil)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), ServeEventMaxBytes)
	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data:") {
			continue // ": ping" keepalives and other SSE fields
		}
		frame := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if frame == "" {
			continue
		}
		if !r.TabGenerationCurrent(tabID, gen) {
			return
		}
		kind, framePath, current, reset := ProbeTabFrame(frame)
		if kind == "runtime_state" {
			r.acceptRemoteRuntimeFrame(tabID, gen, framePath, json.RawMessage(frame))
			continue
		}
		// A takeover notice for the session this tab is viewing flips the
		// spectator pin live: the entry-time probe only runs when the tab
		// enters a session, so a mid-view takeover (or its reversal) would
		// otherwise leave the banner and the composer locked to stale state.
		if kind == "notice" && framePath != "" &&
			(strings.Contains(frame, event.NoticeCodeSessionTakenOver) ||
				strings.Contains(frame, event.NoticeCodeSessionReclaimed)) {
			procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabTakeoverNoticeProbe", func() {
				r.probeSpectatorOwnership(tabID, gen, client, base, framePath)
			}, r.hooks.PanicSink)
		}
		if !r.RouteRemoteTabWireFrame(tabID, gen, framePath, kind, current, reset) {
			continue
		}
		if r.BufferTabResumeFrame(tabID, gen, framePath, kind, json.RawMessage(frame)) {
			continue
		}
		r.PublishRemoteTabFrame(tabID, gen, framePath, kind, json.RawMessage(frame))
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[remote] remoteTabPump: READ-EXIT tab=%s gen=%d err=%v ctxErr=%v", tabID, gen, err, ctx.Err())
	}
	// Only the current generation reacts to an unexpected stream death.
	// Reattach now; the host status hook also retries on connection recovery.
	if ctx.Err() == nil {
		if startRetry := r.ReconnectRemoteTabGeneration(tabID, gen); startRetry {
			log.Printf("[remote] remoteTabPump: DIED tab=%s gen=%d — reattaching", tabID, gen)
			procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabReattach", func() { r.reattachTab(tabID) }, r.hooks.PanicSink)
		}
	}
}
