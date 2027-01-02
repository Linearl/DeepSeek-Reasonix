package planusage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Source is short-lived. Do not persist or log it. The desktop adapter resolves
// only user-global plan-capable connections after the gateway has authorized
// the request. Family selects the wire family (tl2656): "" and "zhipu" keep the
// original GLM coding-plan contract; any other value must be registered in
// Options.FamilyParsers or the source answers "unsupported" without I/O.
type Source struct {
	Identity string
	Endpoint string
	Key      string
	Family   string
}
type Options struct {
	TTL               time.Duration
	MaxAge            time.Duration
	ManualInterval    time.Duration
	RequestsPerMinute int
	// FamilyParsers registers the non-zhipu families (tl2656). The gateway host
	// owns each family's wire parser and endpoint allow-list; planusage owns
	// transport, status mapping, caching and the anonymous alias.
	FamilyParsers map[string]FamilyParser
	// Transport is optional; nil uses http.DefaultTransport. Tests stub the
	// provider wire with it; production leaves it nil.
	Transport http.RoundTripper
}

type Service struct {
	options   Options
	now       func() time.Time
	sources   func() ([]Source, error)
	fetch     func(context.Context, Source) result
	server    string
	transport http.RoundTripper
	parsers   map[string]FamilyParser
	mu        sync.Mutex
	cache     map[string]*slot
	clients   map[string]bucket
}

type slot struct {
	mu          sync.Mutex
	data        Account
	lastAttempt time.Time
	retryAt     time.Time
	failures    int
}
type result struct {
	windows    []Window
	status     string
	code       string
	retryAfter time.Duration
}

func New(server string, options Options, sources func() ([]Source, error)) *Service {
	if options.TTL <= 0 {
		options.TTL = time.Minute
	}
	if options.MaxAge <= 0 {
		options.MaxAge = 10 * time.Minute
	}
	if options.ManualInterval <= 0 {
		options.ManualInterval = 15 * time.Second
	}
	if options.RequestsPerMinute <= 0 {
		options.RequestsPerMinute = 30
	}
	s := &Service{server: server, options: options, now: time.Now, sources: sources,
		transport: options.Transport, parsers: options.FamilyParsers,
		cache: map[string]*slot{}, clients: map[string]bucket{}}
	if s.transport == nil {
		s.transport = http.DefaultTransport
	}
	s.fetch = s.query
	return s
}

// Never derive the public alias from a provider credential. A key rotation must
// discard the cached reading without changing the visible connection alias.
func (s *Service) id(label string, fields ...string) string {
	mac := hmac.New(sha256.New, []byte(s.server))
	mac.Write([]byte(label))
	for _, v := range fields {
		mac.Write([]byte{0})
		mac.Write([]byte(v))
	}
	return hex.EncodeToString(mac.Sum(nil))[:24]
}

// query is the default fetch. The GLM pair (family "" / "zhipu") keeps its
// original path; a registered family dispatches to its injected parser; an
// unregistered non-zhipu family answers without I/O.
func (s *Service) query(ctx context.Context, src Source) result {
	if parser, ok := s.familyParser(src.Family); ok {
		return fetchFamily(ctx, src, s.transport, parser)
	}
	if src.Family == "" || src.Family == zhipuFamily {
		return fetch(ctx, src, s.transport)
	}
	return result{code: "unsupported"}
}

func (s *Service) familyParser(family string) (FamilyParser, bool) {
	if family == "" || family == zhipuFamily {
		return FamilyParser{}, false
	}
	parser, ok := s.parsers[family]
	return parser, ok
}

// aliasPrefix maps a family to its static, anonymous alias prefix. The prefix
// is a fixed family label — never derived from a credential, connection name
// or env var — so the visible alias leaks nothing about the account behind it.
func (s *Service) aliasPrefix(family string) string {
	if family == "" || family == zhipuFamily {
		return "glm"
	}
	if parser, ok := s.familyParser(family); ok {
		if prefix := sanitizeAliasPrefix(parser.Alias); prefix != "" {
			return prefix
		}
	}
	return "plan"
}

// sanitizeAliasPrefix keeps the alias prefix to lowercase hostname-safe
// characters; anything else collapses to a dash (or the generic "plan").
func sanitizeAliasPrefix(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	var kept []rune
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			kept = append(kept, r)
		case r == '-' || r == '_' || r == ' ':
			if len(kept) > 0 && kept[len(kept)-1] != '-' {
				kept = append(kept, '-')
			}
		}
	}
	return strings.Trim(string(kept), "-")
}

func (s *Service) read(ctx context.Context, manual bool) (Snapshot, error) {
	sources, err := s.sources()
	if err != nil {
		return Snapshot{}, err
	}
	accounts := make([]Account, len(sources))
	now := s.now()
	var group sync.WaitGroup
	s.mu.Lock()
	live := make(map[string]*slot, len(sources))
	for i, src := range sources {
		alias := s.aliasPrefix(src.Family) + "-" + s.id("plan-alias", src.Identity, src.Endpoint)
		// Multiple protocol entries can draw from the same provider quota.
		// Share the fetch and cooldown, never the public connection alias.
		id := s.id("plan-cache", src.Endpoint, src.Key)
		item := s.cache[id]
		if item == nil {
			item = &slot{data: Account{Status: "unavailable", Freshness: "expired", Windows: []Window{}}}
			s.cache[id] = item
		}
		live[id] = item
		group.Go(func() {
			accounts[i] = s.account(ctx, src, item, manual, now)
			accounts[i].Alias = alias
		})
	}
	s.cache = live
	s.mu.Unlock()
	group.Wait()
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Alias < accounts[j].Alias })
	return Snapshot{QueriedAt: s.now().UTC(), Accounts: accounts}, nil
}

func (s *Service) account(ctx context.Context, src Source, item *slot, manual bool, start time.Time) Account {
	// The lock covers just this account. A single in-flight refresh serves all
	// overlapping reads, including simultaneous manual requests from different clients.
	item.mu.Lock()
	defer item.mu.Unlock()
	now := s.now()
	a := item.data
	due := a.UpdatedAt == nil || now.Sub(*a.UpdatedAt) >= s.options.TTL || expired(a, now, s.options.MaxAge)
	if manual && now.Sub(item.lastAttempt) >= s.options.ManualInterval {
		due = true
	}
	if src.Key == "" {
		a.Code = "no_key"
		return a
	}
	if due && !start.Before(item.retryAt) && !start.Before(item.lastAttempt) && ctx.Err() == nil {
		attempt, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		res := s.fetch(attempt, src)
		cancel()
		now = s.now().UTC()
		item.lastAttempt = now
		a.Code = res.code
		if res.code == "" {
			item.failures = 0
			item.retryAt = time.Time{}
			a.UpdatedAt = &now
			a.Status = res.status
			a.Windows = res.windows
			// A reset that was already in the past is not evidence of a new window.
			if expired(a, now, s.options.MaxAge) {
				item.retryAt = now.Add(s.options.ManualInterval)
			}
		} else {
			delay := max(res.retryAfter, 15*time.Second<<min(item.failures, 5))
			item.failures++
			item.retryAt = now.Add(delay)
		}
		item.data = a
	}
	switch {
	case expired(a, now, s.options.MaxAge):
		a.Freshness = "expired"
	case a.Code != "" || now.Sub(*a.UpdatedAt) >= s.options.TTL:
		a.Freshness = "stale"
	default:
		a.Freshness = "fresh"
	}
	return a
}

func expired(a Account, now time.Time, maxAge time.Duration) bool {
	if a.UpdatedAt == nil || now.Sub(*a.UpdatedAt) >= maxAge {
		return true
	}
	for _, w := range a.Windows {
		if w.ResetAt != nil && !w.ResetAt.After(now) {
			return true
		}
	}
	return false
}
