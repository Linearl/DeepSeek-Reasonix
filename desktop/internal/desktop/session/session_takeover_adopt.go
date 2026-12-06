package session

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procliveness"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/remote/bootstrap"
	"reasonix/internal/store"
)

// session_takeover_adopt.go — tl2011 D 批 takeover 簇（包142 T1）迁移自根
// session_takeover.go / session_takeover_adopt.go 的发现与收养协议体。
// 分层归属=域服务；禁 import 壳与前端类型。
//
// DiscoverLocalTakeoverServes/TakeoverClient/TakeoverOwnership/EndFailedTakeover
// 的 serve HTTP 管道经 TakeoverHost 注入（main remote_listing.go 原语，remote
// 域所有不改）；adopt 栅栏的 tab 快照半段经 host.BeginAdopt/CommitAdopt 留
// main 壳（App.mu/runtimeRebuildMu 锁获取点留 main，§6-2）。

// DiscoverLocalTakeoverServes enumerates the serve state files under
// <Reasonix home>/remote. The bootstrap wrote them over SFTP; the takeover
// reads them locally because this machine is now where the user sits.
// （原 discoverLocalTakeoverServes 注释随走）
func DiscoverLocalTakeoverServes() []TakeoverServeRecord {
	dir := config.RemoteStateDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []TakeoverServeRecord
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "serve-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		state, err := bootstrap.UnmarshalState(data)
		if err != nil || state.PID <= 0 {
			continue
		}
		if !takeoverProcessAlive(state.PID) {
			// Stale state from a long-dead serve. Probing its dead port only
			// burns handshakes (and can trip client/proxy rate limits).
			continue
		}
		slug := strings.TrimSuffix(strings.TrimPrefix(name, "serve-"), ".json")
		record := TakeoverServeRecord{Slug: slug, State: state}
		// The port file carries the real bound address; the state JSON is the
		// fallback for serves that predate it.
		addr := state.Addr
		if port, err := os.ReadFile(filepath.Join(dir, store.RemoteServePortName(slug))); err == nil {
			if trimmed := strings.TrimSpace(string(port)); trimmed != "" {
				addr = trimmed
			}
		}
		if addr == "" {
			continue
		}
		record.Base = "http://" + addr
		if token, err := os.ReadFile(filepath.Join(dir, store.RemoteServeTokenName(slug))); err == nil {
			record.Token = strings.TrimSpace(string(token))
		}
		if record.Token == "" {
			continue
		}
		out = append(out, record)
	}
	return out
}

// takeoverProcessAlive reports whether a pid is a live process on this host.
// The takeover protocol only ever talks to serves that are actually running;
// everything else is stale state.（原注释随走）
func takeoverProcessAlive(pid int) bool {
	return procliveness.DesktopProcessAlive(pid)
}

// pathWithinDir reports whether child is inside dir (canonical path prefix).
// （原注释随走）
func pathWithinDir(child, dir string) bool {
	child = strings.TrimRight(filepath.Clean(child), string(filepath.Separator)) + string(filepath.Separator)
	dir = strings.TrimRight(filepath.Clean(dir), string(filepath.Separator)) + string(filepath.Separator)
	return strings.HasPrefix(strings.ToLower(child), strings.ToLower(dir))
}

// TakeoverClient 组装经握手认证的 serve 客户端（原 takeoverClient；管道经 host）。
func TakeoverClient(ctx context.Context, host *TakeoverHost, record TakeoverServeRecord) (*http.Client, error) {
	if host == nil || host.NewServeClient == nil || host.ServeHandshake == nil {
		return nil, fmt.Errorf("takeover host unavailable: serve client plumbing not wired")
	}
	client, err := host.NewServeClient(record.Base)
	if err != nil {
		return nil, err
	}
	if err := host.ServeHandshake(ctx, client, record.Base, record.Token); err != nil {
		return nil, err
	}
	return client, nil
}

// TakeoverOwnership 查询 serve 侧会话占有态（原 takeoverOwnership；URL 拼接经
// host.ServeURL）。
func TakeoverOwnership(ctx context.Context, client *http.Client, base, sessionPath string, host *TakeoverHost) (SessionTakeoverView, error) {
	if host == nil || host.ServeURL == nil {
		return SessionTakeoverView{}, fmt.Errorf("takeover host unavailable: serve URL plumbing not wired")
	}
	query := url.Values{"session": []string{sessionPath}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host.ServeURL(base, "/ownership?"+query.Encode()), nil)
	if err != nil {
		return SessionTakeoverView{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return SessionTakeoverView{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return SessionTakeoverView{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return SessionTakeoverView{}, fmt.Errorf("serve /ownership: status %d", resp.StatusCode)
	}
	var view SessionTakeoverView
	if err := json.Unmarshal(body, &view); err != nil {
		return SessionTakeoverView{}, err
	}
	return view, nil
}

// EndFailedTakeover 上报镜像作废（原 endFailedTakeover；管道经 host）。
func EndFailedTakeover(host *TakeoverHost, record TakeoverServeRecord, client *http.Client, grant TakeoverGrant) {
	if host == nil || host.ServeDo == nil || host.ServeURL == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	payload, _ := json.Marshal(map[string]string{"sessionPath": grant.SessionPath, "mirrorId": grant.MirrorID})
	resp, err := host.ServeDo(ctx, client, http.MethodPost, host.ServeURL(record.Base, "/mirror-end"), payload)
	if err == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// AdoptSessionFromLocalServeOnce announces a directly-opened local session to
// a resident serve. It reports false when no serve could be told, so the
// caller can retry.（原 adoptSessionFromLocalServeOnce 注释随走；栅栏 begin/commit
// 经 host 回调留 main 壳，注册表清理经 DropAdoptReservation）
func AdoptSessionFromLocalServeOnce(host *TakeoverHost, reg *TakeoverRegistry, tabID, sessionPath string) bool {
	if host == nil || reg == nil {
		return true
	}
	key := callSessionRuntimeKey(sessionPath)
	if key == "" {
		return true
	}
	fence, attempt := host.BeginAdopt(tabID, sessionPath, key)
	if !attempt {
		return true
	}
	defer func() {
		reg.DropAdoptReservation(key, fence.Revision)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for _, serve := range callDiscoverServesForAdopt(host) {
		workspaceDir := config.ProjectSessionDir(serve.State.Workspace)
		if workspaceDir == "" || !pathWithinDir(sessionPath, workspaceDir) {
			continue
		}
		client, err := TakeoverClient(ctx, host, serve)
		if err != nil {
			continue
		}
		view, err := TakeoverOwnership(ctx, client, serve.Base, sessionPath, host)
		if err != nil {
			continue
		}
		if view.Holder == "serve" || view.Holder == "external" {
			return true
		}
		body, err := json.Marshal(map[string]string{"sessionPath": sessionPath, "writerId": agent.SessionWriterID()})
		if err != nil {
			continue
		}
		rawURL := host.ServeURL(serve.Base, "/adopt")
		resp, err := host.ServeDo(ctx, client, http.MethodPost, rawURL, body)
		if err != nil {
			continue
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		var grant TakeoverGrant
		if json.Unmarshal(respBody, &grant) != nil || grant.MirrorID == "" || grant.ReturnHandoffID == "" || grant.SourceWriterID == "" ||
			grant.TargetWriterID != agent.SessionWriterID() || callSessionRuntimeKey(grant.SessionPath) != key {
			continue
		}
		if host.AfterAdoptGrantHook != nil {
			host.AfterAdoptGrantHook()
		}
		if !host.CommitAdopt(fence, key, tabID, sessionPath, serve, client, grant) {
			EndFailedTakeover(host, serve, client, grant)
			return true
		}
		slog.Info("desktop: local session adopted by serve for remote spectating",
			"tab", tabID, "session", sessionPath, "serve", serve.Base)
		return true
	}
	return false
}

func callDiscoverServesForAdopt(host *TakeoverHost) []TakeoverServeRecord {
	if host == nil || host.DiscoverServesForAdopt == nil {
		return nil
	}
	return host.DiscoverServesForAdopt()
}
