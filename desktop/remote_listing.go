package main

// remote_listing.go — tl2070 波1 后余段：listing 分析载荷（main 侧
// fetchRemoteSessionListing 编排段的私有载荷）。共享 serve HTTP 会话层与
// ServeSessionEntry/RemoteSessionView 已迁 internal/desktop/remote
// （serve_session.go），main 经 remote_shims.go 别名引用。

// remoteSessionListing is one listing snapshot plus the live-running overlay
// used to reconcile listed rows against observed serve activity.
type remoteSessionListing struct {
	entries         []serveSessionEntry
	liveRunning     map[string]bool
	liveCurrentPath string
	preferLive      bool
}
