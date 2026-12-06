package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"

)

const (
	serveSnapshotMaxBytes = 32 << 20
	serveSessionsMaxBytes = 8 << 20
	serveEventMaxBytes    = 8 << 20
)

// This listing-only bridge lets project groups show sessions before the full
// remote-tab attach and event-pump surface lands.

// serveSessionEntry mirrors one GET /sessions row from the Serve.
type serveSessionEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Title      string `json:"title"`
	Turns      int    `json:"turns"`
	Current    bool   `json:"current"`
	Running    bool   `json:"running"`
	TakenOver  bool   `json:"takenOver,omitempty"`
	MtimeMilli int64  `json:"mtimeMilli"`
}

type serveHTTPStatusError struct {
	url        string
	statusCode int
	message    string
}

func (e *serveHTTPStatusError) Error() string {
	if e.message != "" {
		return fmt.Sprintf("%s: status %d: %s", e.url, e.statusCode, e.message)
	}
	return fmt.Sprintf("%s: status %d", e.url, e.statusCode)
}

// RemoteSessionView mirrors one serve /sessions entry on the frontend side.
type RemoteSessionView struct {
	Name           string `json:"name"`
	Path           string `json:"path,omitempty"`
	Title          string `json:"title,omitempty"`
	Turns          int    `json:"turns,omitempty"`
	Current        bool   `json:"current,omitempty"`
	Running        bool   `json:"running,omitempty"`
	LastActivityAt int64  `json:"lastActivityAt,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
}

// serveURL joins a serve base URL and an API path.
func serveURL(base, path string) string {
	return strings.TrimRight(base, "/") + path
}

func newServeHTTPClient(base string) (*http.Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return nil, fmt.Errorf("invalid remote serve URL: %w", err)
	}
	ip := net.ParseIP(parsed.Hostname())
	if parsed.Scheme != "http" || ip == nil || !ip.IsLoopback() || parsed.User != nil {
		return nil, fmt.Errorf("remote serve URL must use loopback HTTP")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{
		Jar:       jar,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// servePost keeps the bounded response text in failures so remote lease and
// busy-state hints reach the desktop surface.
func servePost(ctx context.Context, client *http.Client, url string, body []byte) error {
	_, err := servePostSessionPath(ctx, client, url, body)
	return err
}

const expectedSessionPathHeader = "X-Reasonix-Expected-Session-Path"
const expectedModelSettingsHeader = "X-Reasonix-Expected-Model-Settings"

// servePostForSession fences a foreground mutation to the session the Desktop
// tab displayed when the command was issued. Older Serve binaries ignore the
// optional header and retain their single-session behavior.
func servePostForSession(ctx context.Context, client *http.Client, url string, body []byte, expectedPath string, modelRevision ...string) error {
	if body == nil {
		body = []byte("{}")
	}
	resp, err := serveDoForSession(ctx, client, http.MethodPost, url, body, expectedPath, modelRevision...)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return &serveHTTPStatusError{
		url: url, statusCode: resp.StatusCode, message: strings.TrimSpace(string(data)),
	}
}

// servePostSessionPath preserves the ordinary 2xx contract while reading the
// optional path header returned by session-rotation endpoints. Older Serve
// binaries omit it and keep their legacy untagged single-session behavior.
func servePostSessionPath(ctx context.Context, client *http.Client, url string, body []byte) (string, error) {
	return servePostSessionPathForSession(ctx, client, url, body, "")
}

func servePostSessionPathForSession(ctx context.Context, client *http.Client, url string, body []byte, expectedPath string) (string, error) {
	if body == nil {
		body = []byte("{}")
	}
	resp, err := serveDoForSession(ctx, client, http.MethodPost, url, body, expectedPath)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return strings.TrimSpace(resp.Header.Get("X-Reasonix-Session-Path")), nil
	}
	return "", &serveHTTPStatusError{
		url: url, statusCode: resp.StatusCode, message: strings.TrimSpace(string(data)),
	}
}

// serveDo issues a JSON request; the csrf guard rejects non-JSON POSTs.
func serveDo(ctx context.Context, client *http.Client, method, url string, body []byte) (*http.Response, error) {
	return serveDoForSession(ctx, client, method, url, body, "")
}

func serveDoForSession(ctx context.Context, client *http.Client, method, url string, body []byte, expectedPath string, modelRevision ...string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if len(modelRevision) > 0 && modelRevision[0] != "" {
		req.Header.Set(expectedModelSettingsHeader, modelRevision[0])
	}
	if expectedPath = strings.TrimSpace(expectedPath); expectedPath != "" {
		req.Header.Set(expectedSessionPathHeader, expectedPath)
	}
	return client.Do(req)
}

// serveHandshake exchanges the pre-shared token for the session cookie.
// Serve replies 204 on success; the cookie lands in client's jar.
func serveHandshake(ctx context.Context, client *http.Client, base, token string) error {
	body, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return err
	}
	resp, err := serveDo(ctx, client, http.MethodPost, serveURL(base, "/auth/token"), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return fmt.Errorf("serve auth handshake: status %d", resp.StatusCode)
}

// serveSessions lists the serve's sessions.
func serveSessions(ctx context.Context, client *http.Client, base string) ([]serveSessionEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serveURL(base, "/sessions"), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("serve /sessions: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, serveSessionsMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > serveSessionsMaxBytes {
		return nil, fmt.Errorf("serve /sessions response exceeds %d bytes", serveSessionsMaxBytes)
	}
	var out []serveSessionEntry
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func singleCurrentServeSession(entries []serveSessionEntry) *serveSessionEntry {
	var current *serveSessionEntry
	for i := range entries {
		if !entries[i].Current {
			continue
		}
		if current != nil {
			return nil
		}
		current = &entries[i]
	}
	return current
}











type remoteSessionListing struct {
	entries         []serveSessionEntry
	liveRunning     map[string]bool
	liveCurrentPath string
	preferLive      bool
}



func remoteSessionRunningConflict(entries []serveSessionEntry, live map[string]bool) bool {
	listedPaths := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		listedPaths[entry.Path] = struct{}{}
		if running, ok := live[entry.Path]; entry.Running && ok && !running {
			return true
		}
	}
	for path, running := range live {
		if _, listed := listedPaths[path]; !running && !listed {
			return true
		}
	}
	return false
}

func remoteSessionRunning(listed bool, live map[string]bool, path string, preferLive bool) bool {
	if preferLive {
		if running, ok := live[path]; ok {
			// A raced false can mean a completed turn or remaining background jobs.
			// The bounded refresh resolves the ordinary case; after repeated races,
			// retain the conservative row rather than hiding active background work.
			if listed && !running {
				return true
			}
			return running
		}
	}
	return listed || live[path]
}

func remoteAuthoritativeSessionTitle(hostID, workspace string, current *serveSessionEntry) string {
	if current == nil {
		return ""
	}
	title := strings.TrimSpace(current.Title)
	if override := remoteSessionTitleOverride(hostID, workspace, current.Name); override != "" {
		title = override
	}
	if title == "" {
		title = remoteWorkspaceName(workspace)
	}
	return title
}
