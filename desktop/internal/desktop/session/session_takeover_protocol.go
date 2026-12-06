package session

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"reasonix/internal/agent"
)

// session_takeover_protocol.go — tl2011 D 批 takeover 簇（包142 T2：本体收口段）
// 迁移自根 session_takeover.go 的 serve 扫描与 /handoff 协议体。
// 分层归属=域服务；禁 import 壳与前端类型。
// 留 main（非本件）：QuerySessionTakeover 的本地租约回退段（lease reconcile 簇面）、
// TakeoverSession 的重建事务（runtime/rebind 簇面）、本地授权语义校验
// （TargetWriterID/SessionPath 键 + AfterGrantHook seam，与 endFailedTakeover
// 错误处理耦合）。

// FindTakeoverTarget scans resident serves for one holding (or mirroring) the
// session, and returns a ready-to-use client for it.
// Handshake failures back off: a serve whose token file was rotated by a later
// bootstrap would otherwise burn a failed login every probe.
// （原注释随走；probe 退避经注册表状态对象）
func FindTakeoverTarget(ctx context.Context, reg *TakeoverRegistry, host *TakeoverHost, sessionPath string) (TakeoverServeRecord, *http.Client, SessionTakeoverView, error) {
	records := callDiscoverServesForMirror(host)
	records = callProbesFresh(reg, records)
	var lastErr error
	for _, record := range records {
		client, err := TakeoverClient(ctx, host, record)
		if err != nil {
			callProbesNoteFailure(reg, record.Base)
			lastErr = err
			continue
		}
		view, err := TakeoverOwnership(ctx, client, record.Base, sessionPath, host)
		if err != nil {
			lastErr = err
			continue
		}
		if view.Holder == "serve" && !view.Mirrored {
			return record, client, view, nil
		}
	}
	if lastErr != nil {
		return TakeoverServeRecord{}, nil, SessionTakeoverView{}, fmt.Errorf("no reachable local serve holds this session: %w", lastErr)
	}
	return TakeoverServeRecord{}, nil, SessionTakeoverView{}, fmt.Errorf("no resident serve on this machine holds this session")
}

// RequestTakeoverHandoff 对持有会话的 serve 发起 /handoff 并做授予结构校验
// （原 TakeoverSession 中段协议体：payload 组装/HTTP/结构校验；调用方拿到
// grant 后再做本地授权语义校验并持 runtimeRebuildMu 走重建事务）。
// TakeoverHandoffTimeout 单一事实源：payload 的 timeoutMs 与调用方的 ctx 总预算
// 同源本常量。
func RequestTakeoverHandoff(ctx context.Context, host *TakeoverHost, record TakeoverServeRecord, client *http.Client, sessionPath, mode string) (TakeoverGrant, error) {
	if host == nil || host.ServeDo == nil || host.ServeURL == nil {
		return TakeoverGrant{}, fmt.Errorf("takeover host unavailable: serve HTTP plumbing not wired")
	}
	body, err := json.Marshal(map[string]any{
		"sessionPath":    sessionPath,
		"targetWriterId": agent.SessionWriterID(),
		"force":          true,
		"mode":           mode,
		"timeoutMs":      TakeoverHandoffTimeout.Milliseconds(),
	})
	if err != nil {
		return TakeoverGrant{}, err
	}
	resp, err := host.ServeDo(ctx, client, http.MethodPost, host.ServeURL(record.Base, "/handoff"), body)
	if err != nil {
		return TakeoverGrant{}, fmt.Errorf("takeover handoff: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return TakeoverGrant{}, fmt.Errorf("takeover handoff: %s", strings.TrimSpace(string(respBody)))
	}
	var grant TakeoverGrant
	if err := json.Unmarshal(respBody, &grant); err != nil || grant.MirrorID == "" || grant.HandoffID == "" || grant.SourceWriterID == "" {
		return TakeoverGrant{}, fmt.Errorf("takeover handoff: invalid grant")
	}
	return grant, nil
}

// callProbesFresh/callProbesNoteFailure nil 注册表容忍（&App{} 测试实例：
// 旧 serveProbesFresh 对 nil serveProbeUntil 原样放行/登记跳过——字段访问须
// 先过 nil 指针，不能依赖 nil-receiver 方法守卫）。
func callProbesFresh(reg *TakeoverRegistry, records []TakeoverServeRecord) []TakeoverServeRecord {
	if reg == nil {
		return records
	}
	return reg.ServeProbes.Fresh(records)
}

func callProbesNoteFailure(reg *TakeoverRegistry, base string) {
	if reg == nil {
		return
	}
	reg.ServeProbes.NoteFailure(base)
}
