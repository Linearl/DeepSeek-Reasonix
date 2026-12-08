package devnotify

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultPublicIPEndpoints are lightweight plain-text IP echo endpoints.
// Failure on all endpoints silently degrades to empty string (no public_ip field).
var DefaultPublicIPEndpoints = []string{
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
}

const (
	defaultPublicIPTTL     = 6 * time.Hour
	defaultPublicIPTimeout = 2 * time.Second
)

// PublicIPResolver queries and caches the client's public IP at low frequency.
// On any transport/parse failure it degrades silently to "" so callers omit public_ip.
type PublicIPResolver struct {
	mu        sync.Mutex
	endpoints []string
	ttl       time.Duration
	timeout   time.Duration
	client    *http.Client
	now       func() time.Time

	cachedIP  string
	fetchedAt time.Time
	hasCached bool
}

// NewPublicIPResolver constructs a resolver with sensible low-frequency defaults.
func NewPublicIPResolver(client *http.Client, endpoints []string, ttl time.Duration) *PublicIPResolver {
	if len(endpoints) == 0 {
		endpoints = append([]string(nil), DefaultPublicIPEndpoints...)
	}
	if ttl <= 0 {
		ttl = defaultPublicIPTTL
	}
	if client == nil {
		client = &http.Client{Timeout: defaultPublicIPTimeout}
	}
	return &PublicIPResolver{
		endpoints: endpoints,
		ttl:       ttl,
		timeout:   defaultPublicIPTimeout,
		client:    client,
		now:       time.Now,
	}
}

// Resolve returns a validated cached public IP string, or "" on failure.
func (r *PublicIPResolver) Resolve(ctx context.Context) string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	now := r.now()
	if r.hasCached && now.Sub(r.fetchedAt) < r.ttl {
		ip := r.cachedIP
		r.mu.Unlock()
		return ip
	}
	endpoints := append([]string(nil), r.endpoints...)
	client := r.client
	timeout := r.timeout
	r.mu.Unlock()

	ip := fetchPublicIP(ctx, client, endpoints, timeout)
	r.mu.Lock()
	defer r.mu.Unlock()
	if ip != "" {
		r.cachedIP = ip
		r.fetchedAt = r.now()
		r.hasCached = true
		return ip
	}
	// On transient failure, keep any previous valid IP if not too old; otherwise return "".
	if r.hasCached && r.now().Sub(r.fetchedAt) < r.ttl*2 {
		return r.cachedIP
	}
	return ""
}

// Reset clears the cache (for tests).
func (r *PublicIPResolver) Reset() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cachedIP = ""
	r.fetchedAt = time.Time{}
	r.hasCached = false
}

func fetchPublicIP(ctx context.Context, client *http.Client, endpoints []string, timeout time.Duration) string {
	for _, ep := range endpoints {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			continue
		}
		reqCtx, cancel := context.WithTimeout(ctx, timeout)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ep, nil)
		if err != nil {
			cancel()
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			cancel()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		cancel()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		candidate := strings.TrimSpace(string(body))
		if validPublicIP(candidate) {
			return candidate
		}
	}
	return ""
}

func validPublicIP(s string) bool {
	if s == "" || s == "-" || len(s) > 64 {
		return false
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	return true
}
