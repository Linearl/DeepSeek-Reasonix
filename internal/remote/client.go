package remote

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"path"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"reasonix/internal/netclient"
	"reasonix/internal/remote/forward"
	"reasonix/internal/remote/sftpfs"
)

// tl2167: the supervised connection previously failed silently — desktop.log
// had zero hits for the remote family (EOF / connection lost / auth stop),
// so a user-reported failure was impossible to trace. Every supervisor state
// transition that a user can observe now lands in the default slog logger
// (the desktop installs a rolling-file handler) with host / attempt / error
// / elapsed fields. CLI processes keep the default stderr handler.
func (c *Client) logRemote(level slog.Level, msg string, kv ...any) {
	args := append([]any{"host", c.opts.Host.Name}, kv...)
	slog.Log(context.Background(), level, msg, args...)
}

// Options configures a Client. Host, Auth, and HostKeys are required; the rest
// default sensibly.
type Options struct {
	Host        ResolvedHost
	Auth        AuthOptions
	JumpHosts   []JumpHostOptions // resolved ProxyJump hosts in chain order
	HostKeys    *HostKeyPolicy
	Dialer      netclient.StreamDialer // first-hop transport; nil => direct
	DialTimeout time.Duration          // default 15s
	Keepalive   KeepalivePolicy
	Backoff     BackoffPolicy
	Clock       Clock // nil => real clock
	Rand        *rand.Rand
}

// JumpHostOptions binds one resolved ProxyJump host to credentials owned by
// that hop. Target credentials are never inherited implicitly.
type JumpHostOptions struct {
	Host ResolvedHost
	Auth AuthOptions
}

// Client is a supervised SSH connection: it dials, verifies the host key,
// attaches forwards, keeps the link alive, and reconnects with backoff. It
// shares one SFTP session and one forward.Set across its lifetime.
type Client struct {
	opts     Options
	clock    Clock
	rng      *rand.Rand
	hub      *statusHub
	forwards *forward.Set

	mu          sync.Mutex
	ssh         *ssh.Client
	hops        []*ssh.Client
	sftp        *sftpfs.FS
	generation  uint64 // bumps on every (re)connect; SFTP handles carry it
	status      Status
	closed      bool
	hopHosts    map[string]ResolvedHost
	hopAuths    map[string]*AuthOptions // fallback auth cache, keyed by user+addr
	hopRawAuths map[string]*AuthOptions // configured auth by alias; aliases may share an endpoint

	// pagers holds the per-directory paged-listing sessions (tl2188r5 S1):
	// key = remote dir path. Each pager owns its own SFTP subsystem session
	// and dir handle; both die with the connection, so every (re)connect
	// clears the registry (installConn / teardownConn) — the next DirPage
	// for the path starts a fresh listing.
	pagers map[string]*sftpfs.DirPager

	// healthySessionMinOverride lets tests shorten the backoff-reset session
	// threshold; 0 uses healthySessionMin.
	healthySessionMinOverride time.Duration

	// pokeCrashLoopFloorOverride lets tests shorten the crash-loop pacing
	// floor; 0 uses pokeCrashLoopFloor.
	pokeCrashLoopFloorOverride time.Duration

	// pokeCrashLoopThresholdOverride lets tests adjust the crash-loop
	// detection threshold; 0 uses pokeCrashLoopThreshold.
	pokeCrashLoopThresholdOverride time.Duration

	// pokeBackoffCapOverride lets tests cap the exponential poke backoff; 0
	// uses pokeBackoffCap (tl2188r5 S2).
	pokeBackoffCapOverride time.Duration

	// pokeFastDeaths counts consecutive crash-loop deaths (< threshold) on
	// the poke path (tl2188r5 S2): the R4 fixed floor paces the first fast
	// death; consecutive ones escalate exponentially so a server that keeps
	// killing fresh sessions meets a widening gap instead of a 500ms drum.
	// A session that lives past the threshold (or past healthySessionMin)
	// resets the count.
	pokeFastDeaths int

	// tl2188r5 S2 (同 op 连败熔断): consecutive WithSFTP ops that exhausted
	// the full heal budget without recovering. Three consecutive exhaustions
	// on the same connection open the breaker; any successful op closes it.
	// This is the mechanical end of the 135-round reconnect storm: ops stop
	// driving poke reconnects during the cooldown instead of every one of
	// them re-triggering the heal cycle.
	staleFailStreak  int
	breakerOpenUntil time.Time

	// staleBreakerThresholdOverride lets tests lower the open threshold; 0
	// uses staleBreakerThreshold.
	staleBreakerThresholdOverride int

	// staleBreakerCooldownOverride lets tests shorten the cooldown; 0 uses
	// staleBreakerCooldown.
	staleBreakerCooldownOverride time.Duration

	// lostPoke carries stale-session reports (WithSFTP) to the watch loop:
	// a NAS sshd can kill the SFTP subsystem while the transport stays up,
	// so the supervisor must be told rather than wait for a transport-level
	// disconnect signal that never comes.
	lostPoke chan error

	// healMu serializes the WithSFTP heal cycle (tl2188r4 C2). Concurrent ops
	// that hit a stale session must not each drive their own poke+reconnect —
	// that is the reconnect storm. One op drives the heal; the rest wait for
	// it to complete and retry against the fresh handle.
	healMu sync.Mutex

	// staleRetryWindow overrides the WithSFTP bounded wait for tests; 0 uses
	// staleRetryWindow.
	staleRetryWindow time.Duration

	cancel context.CancelFunc
	done   chan struct{}
}

// hopAuthFor returns a persistent AuthOptions for a jump host. It deliberately
// omits the target's Password/Passphrase closures and gives each jump host its
// own secret cache, so the target's password_env is never sent to a jump host
// and one hop's typed secret is never reused for another. The instance persists
// for the Client's lifetime so reconnects do not re-prompt for jump secrets.
func (c *Client) hopAuthFor(hop ResolvedHost) *AuthOptions {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hopAuths == nil {
		c.hopAuths = map[string]*AuthOptions{}
	}
	key := hopAuthKey(hop)
	if a, ok := c.hopAuths[key]; ok {
		return a
	}
	a := &AuthOptions{
		SecretPrompt: c.opts.Auth.SecretPrompt,
		DisableAgent: c.opts.Auth.DisableAgent,
	}
	c.hopAuths[key] = a
	return a
}

func hopAuthKey(hop ResolvedHost) string { return hop.User + "\x00" + hop.Addr() }

// resolveHop returns the pre-resolved config/ssh_config host when the assembly
// layer supplied one, with a conservative ad-hoc fallback for low-level users.
func (c *Client) resolveHop(raw string) (ResolvedHost, *AuthOptions, error) {
	c.mu.Lock()
	hop, ok := c.hopHosts[raw]
	auth := c.hopRawAuths[raw]
	c.mu.Unlock()
	if ok {
		return hop, auth, nil
	}
	userName, hostName, port, err := ParseTarget(raw)
	if err != nil {
		return ResolvedHost{}, nil, err
	}
	hop = ResolvedHost{Name: raw, HostName: hostName, Port: port, User: userName}
	applyHostDefaults(&hop)
	return hop, c.hopAuthFor(hop), nil
}

// New creates a Client. It does not dial; call Start.
func New(opts Options) (*Client, error) {
	if opts.Host.HostName == "" {
		return nil, errors.New("remote: Options.Host has no hostname")
	}
	if opts.HostKeys == nil {
		opts.HostKeys = &HostKeyPolicy{}
	}
	clock := opts.Clock
	if clock == nil {
		clock = realClock{}
	}
	rng := opts.Rand
	if rng == nil {
		rng = rand.New(rand.NewSource(time.Now().UnixNano()))
	}
	c := &Client{
		opts:                      opts,
		clock:                     clock,
		rng:                       rng,
		hub:                       newStatusHub(),
		status:                    StatusIdle,
		done:                      make(chan struct{}),
		lostPoke:                  make(chan error, 1),
		hopHosts:                  map[string]ResolvedHost{},
		hopAuths:                  map[string]*AuthOptions{},
		hopRawAuths:               map[string]*AuthOptions{},
		pagers:                    map[string]*sftpfs.DirPager{},
	}
	if len(opts.JumpHosts) > 0 && len(opts.JumpHosts) != len(opts.Host.ProxyJump) {
		return nil, fmt.Errorf("remote: %d resolved jump hosts for %d ProxyJump entries", len(opts.JumpHosts), len(opts.Host.ProxyJump))
	}
	for i, jump := range opts.JumpHosts {
		if jump.Host.HostName == "" {
			return nil, fmt.Errorf("remote: ProxyJump %d has no hostname", i+1)
		}
		raw := opts.Host.ProxyJump[i]
		auth := jump.Auth
		c.hopHosts[raw] = jump.Host
		c.hopRawAuths[raw] = &auth
	}
	c.forwards = forward.NewSet(nil)
	return c, nil
}

// Subscribe registers a status callback; it receives the current event
// immediately and every subsequent transition. Callbacks must not block.
func (c *Client) Subscribe(fn func(StatusEvent)) (cancel func()) {
	return c.hub.subscribe(fn)
}

// Status returns the last published status event.
func (c *Client) Status() StatusEvent { return c.hub.current() }

// Forwards returns the port-forward registry bound to this client's lifecycle.
func (c *Client) Forwards() *forward.Set { return c.forwards }

// SSH returns the current ssh client, or ErrNotConnected while down.
func (c *Client) SSH() (*ssh.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ssh == nil {
		return nil, ErrNotConnected
	}
	return c.ssh, nil
}

// SFTP returns the shared SFTP handle, lazily created for the current
// connection. Handles obtained before a reconnect return ErrDisconnected on
// use; re-fetch via SFTP.
func (c *Client) SFTP() (*sftpfs.FS, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ssh == nil {
		return nil, ErrNotConnected
	}
	if c.sftp != nil {
		return c.sftp, nil
	}
	fsys, err := sftpfs.New(c.ssh)
	if err != nil {
		return nil, err
	}
	c.sftp = fsys
	return c.sftp, nil
}

// staleRetryWindow bounds how long WithSFTP rides out a forced reconnect
// before handing the original error back to the caller. Production dials to
// a LAN NAS complete well inside this; a host that stays down for 10s is a
// real outage and the user should see the error (plus the existing
// "disconnect and reconnect" guidance) instead of a hanging UI.
const staleRetryWindow = 10 * time.Second

// sftpProbeTimeout bounds the pre-reuse liveness probe (tl2188r2). A healthy
// LAN NAS answers RealPath in single-digit milliseconds; 3s means the session
// is wedged even though the transport passes traffic, and must be rebuilt
// rather than handed to the op.
const sftpProbeTimeout = 3 * time.Second

// maxStaleHealRounds bounds how many forced reconnects a single WithSFTP call
// may drive (tl2188r2). Production (18:27:45 desktop.log) showed the NAS
// killing even fresh SFTP sessions — 322ms / 685ms after restore — so the R1
// single retry could land on an already-dead generation. Two heal rounds ride
// out consecutive fresh-connection deaths inside the same bounded window.
const maxStaleHealRounds = 2

// WithSFTP runs fn with the shared SFTP handle and heals the stale-session
// failure mode (tl2188): a NAS sshd can kill the SFTP subsystem while the
// SSH transport stays up, after which pkg/sftp fails every later request
// instantly with its connection-lost family (production shape: "connection
// lost: EOF" at elapsed_ms=0, repeating until a manual reconnect).
//
// tl2188r2 adds two layers on top of the R1 heal:
//   - a liveness probe (RealPath ".") runs against the cached handle before
//     every op, so a poisoned session is detected by the probe instead of by
//     a failed user op — the fn body runs once against a healthy handle
//     instead of failing first;
//   - the heal retries up to maxStaleHealRounds times within the bounded
//     window, riding out servers that kill freshly-established sessions.
//
// On the connection-lost class WithSFTP pokes the supervisor to redial
// immediately (tl2188r2: poke-driven redials skip the reconnect backoff),
// waits bounded for the restored connection, and retries against a fresh
// handle. The caller sees one error at most; every step of the recovery
// lands in the log stream (stale detection Warn, supervisor's connection
// lost / reconnecting / restored, recovery Info).
//
// tl2188r5 S2 (同 op 连败熔断): ops that exhaust the FULL heal budget count
// toward a per-connection streak; at staleBreakerThreshold consecutive
// exhaustions the breaker opens and further ops fail fast with
// ErrStaleBreakerOpen WITHOUT probing or poking — nothing re-fuels the
// reconnect loop for one cooldown (the 135-round storm's mechanical end).
// The breaker self-lifts after the cooldown (half-open: the next op runs the
// heal cycle again) and any successful op closes it; a new transport resets
// it (installConn).
func (c *Client) WithSFTP(ctx context.Context, fn func(*sftpfs.FS) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// tl2188r5 S2: breaker open → fail fast. No probe (the server just
	// killed sessions through maxStaleHealRounds full heal budgets — a probe
	// would only confirm what the streak already knows), no poke (the storm
	// fuel), no heal (the budget was already exhausted streak times).
	if open, remaining := c.staleBreakerRemaining(); open {
		return fmt.Errorf("%w (cooldown %dms)", ErrStaleBreakerOpen, remaining.Milliseconds())
	}
	fs, err := c.SFTP()
	if err != nil {
		// tl2188r4: ErrNotConnected is healable — the supervisor may be
		// mid-reconnect (teardownConn sets ssh=nil briefly). Enter the heal
		// cycle instead of failing immediately.
		if !errors.Is(err, ErrNotConnected) {
			return err
		}
		fs = nil // force heal cycle
	}
	var firstErr error
	if fs != nil {
		firstErr = c.probeStale(ctx, fs)
		if firstErr == nil {
			firstErr = fn(fs)
			if firstErr == nil {
				// tl2188r5 S2: a completed op is fresh evidence the server
				// behaves — clear the streak and close a possibly-open breaker.
				c.recordStaleSuccess()
			}
			if !sftpfs.IsConnLost(firstErr) {
				return firstErr
			}
		}
	} else {
		firstErr = ErrNotConnected
	}
	healStart := c.clock.Now()
	deadline := healStart.Add(c.staleRetryWindowOrDefault())
	lastErr := firstErr

	// tl2188r4 C2: serialize the heal cycle. Concurrent ops that hit a stale
	// session must not each drive their own poke+reconnect — that is the
	// reconnect storm (production 17:14:40-41: three list_dir ops all poked
	// simultaneously). One op drives the heal; the rest wait for it to
	// complete and retry against the fresh handle.
	c.healMu.Lock()
	// After acquiring the lock, the connection may already be fresh (another
	// op's heal reconnected). Probe again: if the handle is healthy, skip the
	// poke and retry directly.
	if fresh, ferr := c.SFTP(); ferr == nil {
		if probeErr := c.probeStale(ctx, fresh); probeErr == nil {
			retryErr := fn(fresh)
			if retryErr == nil {
				c.healMu.Unlock()
				c.recordStaleSuccess()
				c.logRemote(slog.LevelInfo, "remote: sftp op recovered after reconnect",
					"stale_wait_ms", c.clock.Now().Sub(healStart).Milliseconds(), "first_error", remoteErrString(firstErr))
				return nil
			}
			lastErr = retryErr
			if !sftpfs.IsConnLost(retryErr) {
				c.healMu.Unlock()
				return lastErr
			}
		}
	}
	// Still stale (or probe inconclusive): drive the heal cycle.
	healExhausted := true
	for range maxStaleHealRounds {
		c.invalidateConn(lastErr)
		remaining := deadline.Sub(c.clock.Now())
		if remaining <= 0 {
			break
		}
		if !c.awaitConnected(ctx, remaining) {
			break
		}
		fresh, ferr := c.SFTP()
		if ferr != nil {
			break // surface the original op error, not the fetch race
		}
		retryErr := fn(fresh)
		if retryErr == nil {
			c.healMu.Unlock()
			c.recordStaleSuccess()
			c.logRemote(slog.LevelInfo, "remote: sftp op recovered after reconnect",
				"stale_wait_ms", c.clock.Now().Sub(healStart).Milliseconds(), "first_error", remoteErrString(firstErr))
			return nil
		}
		lastErr = retryErr
		if !sftpfs.IsConnLost(retryErr) {
			healExhausted = false // a non-stale failure ended the cycle
			break
		}
	}
	c.healMu.Unlock()
	if healExhausted && sftpfs.IsConnLost(lastErr) {
		// tl2188r5 S2: every heal round burned and the op is still
		// connection-lost — this is the storm fuel shape; count it.
		c.recordStaleFailure()
	}
	c.logRemote(slog.LevelWarn, "remote: sftp op retry failed after reconnect",
		"stale_wait_ms", c.clock.Now().Sub(healStart).Milliseconds(), "first_error", remoteErrString(firstErr), "error", lastErr.Error())
	return lastErr
}

// DirPage returns the next page of up to max entries for dir (tl2188r5 S1,
// 策略面): the pager owns its own SFTP subsystem session and dir handle, so a
// 74K-entry listing is delivered as caller-paced pages instead of one
// unbounded READDIR burst. done=true reports the listing complete. The first
// call for a dir opens the session (INIT+OPENDIR lazily inside the first
// page); subsequent calls reuse the handle; completion or error retires the
// pager. A reconnect clears every pager (installConn/teardownConn) — the
// next DirPage restarts the listing from the top, which is correct because
// the old handle died with the old session.
//
// tl2188r7 判活自愈口 (the R1-R2 stale-connection heal, applied to the pager
// path): creating a pager probes the shared handle first and heals a stale
// connection through the WithSFTP cycle (same probe → serial heal → bounded
// budget → S2 breaker — no second liveness mechanism), and a pager whose
// channel dies with a connection-lost error on the FIRST touch (Delivered
// still 0 — nothing handed to the caller yet) enters that same cycle before
// the error reaches the caller. tl2188r8 grew the first-touch cycle a
// bounded paced rebuild budget (pagerRebuildRetries — the pager-path twin of
// maxStaleHealRounds, riding out a burst of fresh-session kills right after
// a restore); tl2188r8r2 WITHDREW the interim opening of the heal mouth to
// continuation pages: an inline continuation rebuild returns PAGE 1 (SFTP
// readdir has no seek — the cursor dies with the channel), which is the
// wrong page for a page-k+1 caller, and the frontend de-dup turns the
// replay into a silent no-growth spin. Continuation failures report
// honestly; the frontend's 重试 button re-arms a fresh listing (the R7
// contract). See the continuation comment at the heal gate below.
//
// tl2188r6's killer-directory verdict/cooldown was REMOVED in tl2188r7: the
// per-path server-fault reading it encoded was disproven AT THE TIME
// (WinSCP and a Go probe both list the same paths fine — the "killer
// directories" were healthy then), and the cooldown was sentencing
// stale-connection first-touch EOFs on healthy paths to a 30s refusal.
// tl2188r7 heals the actual fault instead. The server-side directory fault
// itself later re-appeared time-variable (20261216: 4 of 16 subdirectories
// refused to list at all, 6/6 fresh connections, both client stacks) — that
// evidence and the re-adjudication candidates live in the delivery report,
// NOT in this code: no verdict, no cooldown, errors stay in the
// connection-lost family and retryable.
func (c *Client) DirPage(ctx context.Context, dir string, max int) ([]sftpfs.Entry, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	// "~" and "~/..." resolve from the session's canonical start directory —
	// the protocol does not expand tildes (same semantics as sftpfs.List).
	// Resolution happens before the registry lookup keys on the RESOLVED
	// path, so repeat pages skip the extra round trip.
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if fs, ferr := c.SFTP(); ferr == nil {
			if home, rerr := fs.RealPath(ctx, "."); rerr == nil {
				dir = path.Join(home, strings.TrimPrefix(strings.TrimPrefix(dir, "~"), "/"))
			}
		}
	}
	p, err := c.pagerFor(ctx, dir)
	if err != nil {
		return nil, true, err
	}
	entries, done, err := p.Next(ctx, max)
	if err != nil || done {
		// Complete (handle closed server-side) or dead (transport/session/
		// canceled round trip): retire the pager either way.
		c.retirePager(dir, p)
	}
	if err == nil {
		return entries, done, nil
	}
	if !sftpfs.IsConnLost(err) {
		return entries, done, err
	}
	// tl2188r8r2: the heal gate stays Delivered()==0 (the R7 contract) —
	// FIRST-TOUCH connection deaths only. The interim ANY-touch opening is
	// WITHDRAWN: a continuation page (delivered>0) that inline-heals would
	// get a rebuilt pager returning PAGE 1 (SFTP readdir has no seek — the
	// cursor died with the channel), i.e. the wrong page for a caller asking
	// for page k+1; the frontend de-dups appends by path, so the replay
	// lands as zero growth and the user sees "clicked 加载更多, nothing
	// happened". The honest continuation error + the frontend's existing 重试
	// button (which re-arms a fresh listing) is the better contract until
	// the fast-forward fix lands, and the fast-forward fix needs
	// same-directory ordering stability across two independent OPENDIRs —
	// unproven on the NAS (20261216: the 08:21:04 target directory would not
	// list at all, 6/6 fresh connections EOF; see the delivery report,
	// 返工停手 section).
	//
	// What tl2188r8 KEEPS (first touch only): the R7 heal cycle grows the
	// bounded paced rebuild budget — the pager-path twin of
	// maxStaleHealRounds. The first retry is immediate (the R7 latency); a
	// failure after THAT is the burst-kill shape (the WithSFTP doc records
	// the NAS killing fresh sessions 322ms/685ms after restore), so further
	// rebuilds wait pagerRebuildBackoff before each attempt, giving the
	// server's session budget time to settle. Bounded at
	// pagerRebuildRetries rebuilds and paced — no loops, no storm. A
	// transport that dies during the backoff is healed through pagerFor's
	// probe (supervisor redial), never skipped. Non-connection-lost failures
	// and exhausted budgets return the error — the caller sees one error at
	// most, as before. On a server-side directory fault (the 20261216 toxic
	// dirs) this degrades to 4 establishments against the fault and an
	// honest error — bounded, visible, retryable.
	if p.Delivered() == 0 {
		if herr := c.WithSFTP(ctx, func(*sftpfs.FS) error { return nil }); herr == nil {
			for attempt := 0; ; attempt++ {
				if attempt > 0 && !c.pagerRebuildWait(ctx, attempt-1) {
					return entries, done, err
				}
				// tl2188r9: the FINAL rebuild slot switches the wire path to
				// the trailing-slash equivalent form (dir+"/" — SFTP treats
				// both as the same directory). The 20261216 NAS shape: the
				// bare OPENDIR of a directory dies while the trailing-slash
				// OPENDIR of the SAME directory lives (same-window triple:
				// bare dead → slash alive → bare dead again, 22s). Cache key
				// and the entries' Path stay the ORIGINAL dir (path.Join
				// normalizes the slash away) — zero frontend change. Budget
				// unchanged: 4 establishments total (bare ×3 + slash ×1).
				wirePath := dir
				isSlashAttempt := attempt == pagerRebuildRetries
				if isSlashAttempt {
					wirePath = trailingSlashForm(dir)
					if wirePath == dir {
						// "/" itself, empty, or already slash-terminated:
						// the equivalent form adds nothing — keep retrying
						// the bare path and report honestly.
						isSlashAttempt = false
					}
				}
				p2, perr := c.pagerForAs(ctx, dir, wirePath)
				if perr != nil {
					return entries, done, perr
				}
				e2, d2, err2 := p2.Next(ctx, max)
				if err2 != nil {
					c.retirePager(dir, p2)
				}
				if isSlashAttempt {
					// 打点（装机可见）：fallback 触发即打一行，带 path 与结果。
					result := "OK"
					if err2 != nil {
						result = "failed"
					}
					c.logRemote(slog.LevelInfo, "remote: opendir trailing-slash fallback",
						"path", dir, "result", result, "error", remoteErrString(err2))
				}
				if err2 == nil {
					return e2, d2, nil
				}
				if !sftpfs.IsConnLost(err2) || attempt >= pagerRebuildRetries {
					return entries, done, err2
				}
				err = err2
			}
		}
	}
	return entries, done, err
}

// trailingSlashForm returns dir+"/" for a non-empty directory path that does
// not already end in a slash; anything else (empty, "/", "foo/") comes back
// unchanged — the equivalent form would be identical or meaningless.
func trailingSlashForm(dir string) string {
	if dir == "" || strings.HasSuffix(dir, "/") {
		return dir
	}
	return dir + "/"
}

// pagerRebuildRetries bounds the paced pager rebuilds AFTER the immediate
// heal retry (tl2188r8): 1 initial pager + 1 immediate retry + 2 paced
// rebuilds = 4 establishments, the same order of magnitude maxStaleHealRounds
// gives the shared handle. A server that kills MORE than a burst of fresh
// sessions is a real fault the user should see (and the S2 breaker still
// guards the shared-handle ops underneath).
const pagerRebuildRetries = 2

const (
	// pagerRebuildBackoff paces the rebuilds after the immediate retry:
	// 250ms then 500ms. LAN dials are milliseconds; these gaps exist to let
	// a server that just restored settle its session budget (the 0214
	// relapse shape), far below the staleRetryWindow an outage rides.
	pagerRebuildBackoff = 250 * time.Millisecond
	// pagerRebuildBackoffCap caps the exponential step.
	pagerRebuildBackoffCap = 500 * time.Millisecond
)

// pagerRebuildWait waits out the backoff before a paced rebuild (attempt 0 →
// 250ms, attempt 1 → capped 500ms); false = ctx ended first, no rebuild.
func (c *Client) pagerRebuildWait(ctx context.Context, attempt int) bool {
	d := pagerRebuildBackoff << attempt
	if d > pagerRebuildBackoffCap || d <= 0 {
		d = pagerRebuildBackoffCap
	}
	timer := c.clock.After(d)
	select {
	case <-timer:
		return true
	case <-ctx.Done():
		return false
	}
}

// DirPageClose drops the pager for dir without reading the rest of the
// listing (frontend collapsed the dir / navigated away). No-op when no
// pager is live.
func (c *Client) DirPageClose(dir string) {
	c.mu.Lock()
	p, ok := c.pagers[dir]
	delete(c.pagers, dir)
	c.mu.Unlock()
	if ok {
		_ = p.Close()
	}
}

// pagerFor returns the live pager for dir, creating (and registering) a new
// one when none exists. Creation includes the wire INIT handshake; it holds
// c.mu for that single round trip (sub-millisecond on a LAN, and explorer
// page requests for the same dir are serialized by the frontend's seq
// guard, so contention is bounded).
//
// tl2188r7 判活口: creating a NEW pager runs the shared handle through the
// WithSFTP liveness probe first (one RealPath round trip on the creation
// path only — paging an already-live pager costs no extra round trip). A
// stale connection is healed inside that call (poke → supervisor redial →
// bounded wait → breaker), so the subsystem channel is opened against a
// transport the client has actually verified, instead of dying ~134ms later
// with the production "connection lost: read header: EOF". WithSFTP is the
// single liveness/heal implementation — the pager path rides it, it does
// not duplicate it.
func (c *Client) pagerFor(ctx context.Context, dir string) (*sftpfs.DirPager, error) {
	return c.pagerForAs(ctx, dir, dir)
}

// pagerForAs is pagerFor with the WIRE path decoupled from the cache key
// (tl2188r9): cacheKey is the caller-visible directory (registry key and the
// entries' Path base), wirePath is what the OPENDIR actually sends — the
// trailing-slash fallback needs "dir" in the registry but "dir/" on the
// wire. Production callers use pagerFor (key == wire).
func (c *Client) pagerForAs(ctx context.Context, cacheKey, wirePath string) (*sftpfs.DirPager, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, ErrNotConnected
	}
	if p, ok := c.pagers[cacheKey]; ok {
		c.mu.Unlock()
		return p, nil
	}
	c.mu.Unlock()
	// Probe + heal with the shared-handle machinery. noop fn: WithSFTP
	// returns once the shared handle probes healthy, which is exactly the
	// guarantee the new subsystem channel needs. Reused live pagers never
	// reach this line (zero extra round trips).
	if err := c.WithSFTP(ctx, func(*sftpfs.FS) error { return nil }); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.pagers[cacheKey]; ok {
		return p, nil // a concurrent page request already created it
	}
	if c.ssh == nil {
		return nil, ErrNotConnected
	}
	p, err := sftpfs.NewDirPager(c.ssh, wirePath)
	if err != nil {
		return nil, err
	}
	c.pagers[cacheKey] = p
	return p, nil
}

// retirePager drops and closes the pager for dir if it is still the
// registered one (a reconnect may have retired it already).
func (c *Client) retirePager(dir string, p *sftpfs.DirPager) {
	c.mu.Lock()
	if c.pagers[dir] == p {
		delete(c.pagers, dir)
	} else {
		p = nil // someone else already retired it; don't double-close
	}
	c.mu.Unlock()
	if p != nil {
		_ = p.Close()
	}
}

// closeAllPagers tears every live pager down (connection died or was
// replaced; the sessions are bound to the old transport).
func (c *Client) closeAllPagers() {
	c.mu.Lock()
	old := c.pagers
	c.pagers = map[string]*sftpfs.DirPager{}
	c.mu.Unlock()
	for _, p := range old {
		_ = p.Close()
	}
}

// probeStale runs one minimal request against the shared handle before the
// op (tl2188r2 复用前活性探针). It reports an error only on definite
// session-death signals: the connection-lost family (instant — pkg/sftp
// caches the broadcast) or a probe timeout on a still-live context (wedged
// session). Any other error is inconclusive — the op itself will classify it
// through the same heal path — so a probe never triggers a reconnect the
// connection state does not justify.
func (c *Client) probeStale(ctx context.Context, fs *sftpfs.FS) error {
	pctx, cancel := context.WithTimeout(ctx, sftpProbeTimeout)
	defer cancel()
	_, perr := fs.RealPath(pctx, ".")
	if perr == nil {
		return nil
	}
	if sftpfs.IsConnLost(perr) {
		return perr
	}
	if ctx.Err() == nil && errors.Is(perr, context.DeadlineExceeded) {
		return perr
	}
	return nil
}

// staleRetryWindowOrDefault allows tests to shorten the bounded wait; the
// production default is staleRetryWindow.
func (c *Client) staleRetryWindowOrDefault() time.Duration {
	if c.staleRetryWindow > 0 {
		return c.staleRetryWindow
	}
	return staleRetryWindow
}

// invalidateConn forces the supervisor to treat the current connection as
// dead and redial now. No-op when the supervisor is already down — there is
// nothing to poke, and the pending redial will publish Connected for
// awaitConnected. The poke is best-effort (buffered, never blocks): if the
// supervisor misses it, keepalive still recovers, just slower.
func (c *Client) invalidateConn(reason error) {
	c.mu.Lock()
	down := c.ssh == nil
	c.mu.Unlock()
	if down {
		return
	}
	c.logRemote(slog.LevelWarn, "remote: stale sftp detected, forcing reconnect",
		"error", remoteErrString(reason))
	select {
	case c.lostPoke <- reason:
	default:
	}
}

// awaitConnected blocks until the supervisor publishes a fresh Connected
// (true), Stopped, or the deadline/ctx expires (false). The status snapshot
// delivered at subscribe time is deliberately discarded: when a stale SFTP
// session poisoned an op, the supervisor still reports the now-dead
// connection as Connected, so only a transition that happens after the poke
// proves a working link.
func (c *Client) awaitConnected(ctx context.Context, max time.Duration) bool {
	ch := make(chan StatusEvent, 4)
	cancel := c.Subscribe(func(ev StatusEvent) {
		select {
		case ch <- ev:
		default:
		}
	})
	defer cancel()
	var snapshot StatusEvent
	select {
	case snapshot = <-ch:
	default:
	}
	if snapshot.Status == StatusStopped {
		return false
	}
	// One deadline timer for the whole loop: creating it inside the select
	// would restart the timer on every iteration, and during a reconnect
	// storm the event case is ready so often the timer would never win.
	deadline := c.clock.After(max)
	for {
		select {
		case <-ctx.Done():
			return false
		case ev := <-ch:
			switch ev.Status {
			case StatusConnected:
				return true
			case StatusStopped:
				return false
			}
		case <-deadline:
			return false
		}
	}
}

// ExecResult is the outcome of a one-shot remote command.
type ExecResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// Exec runs cmd via `sh -c` on a fresh session and collects its output.
func (c *Client) Exec(ctx context.Context, cmd string) (ExecResult, error) {
	cl, err := c.SSH()
	if err != nil {
		return ExecResult{}, err
	}
	type res struct {
		out ExecResult
		err error
	}
	ch := make(chan res, 1)
	go func() {
		sess, serr := cl.NewSession()
		if serr != nil {
			ch <- res{err: serr}
			return
		}
		defer sess.Close()
		var stdout, stderr bytes.Buffer
		sess.Stdout = &stdout
		sess.Stderr = &stderr
		runErr := sess.Run(cmd)
		out := ExecResult{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
		if runErr != nil {
			var ee *ssh.ExitError
			if errors.As(runErr, &ee) {
				out.ExitCode = ee.ExitStatus()
				ch <- res{out: out}
				return
			}
			ch <- res{out: out, err: runErr}
			return
		}
		ch <- res{out: out}
	}()
	select {
	case <-ctx.Done():
		return ExecResult{}, ctx.Err()
	case r := <-ch:
		return r.out, r.err
	}
}

// Start dials and blocks until the first Connected (returns nil) or an
// unrecoverable error / ctx cancellation (returns the error). The supervisor
// keeps running after a successful Start; call Close to stop it.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("remote: client closed")
	}
	superCtx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.mu.Unlock()

	firstResult := make(chan error, 1)
	go c.supervise(superCtx, firstResult)

	select {
	case <-ctx.Done():
		cancel()
		return ctx.Err()
	case err := <-firstResult:
		return err
	}
}

// Close stops the supervisor and releases the connection, forwards, and SFTP.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cancel := c.cancel
	c.mu.Unlock()

	if cancel != nil {
		cancel()
		<-c.done
	} else {
		c.teardownConn()
		c.publish(StatusStopped, 0, nil)
	}
	c.forwards.Close()
	return nil
}

// supervise is the single goroutine that owns the connection lifecycle.
func (c *Client) supervise(ctx context.Context, firstResult chan<- error) {
	defer close(c.done)
	firstDone := false
	sendFirst := func(err error) {
		if !firstDone {
			firstDone = true
			firstResult <- err
		}
	}

	attempt := 0
	for {
		if attempt == 0 {
			c.publish(StatusConnecting, 0, nil)
		} else {
			c.publish(StatusReconnecting, attempt, nil)
			c.logRemote(slog.LevelWarn, "remote: reconnecting", "attempt", attempt)
		}

		dialStart := c.clock.Now()
		cl, hops, err := dialSSH(ctx, dialConfig{
			host:        c.opts.Host,
			auth:        &c.opts.Auth,
			resolveHop:  c.resolveHop,
			hostKeys:    c.opts.HostKeys,
			dialer:      c.opts.Dialer,
			dialTimeout: c.opts.DialTimeout,
		})
		if err != nil {
			elapsed := c.clock.Now().Sub(dialStart)
			if ctx.Err() != nil {
				c.publish(StatusStopped, attempt, ctx.Err())
				sendFirst(ctx.Err())
				return
			}
			if errors.Is(err, ErrAuthFailed) || errors.Is(err, ErrHostKeyMismatch) || errors.Is(err, ErrHostKeyRejected) {
				// Unrecoverable: stop rather than loop.
				c.logRemote(slog.LevelWarn, "remote: dial failed, stopping (unrecoverable auth/host-key)", "attempt", attempt, "elapsed_ms", elapsed.Milliseconds(), "error", err.Error())
				c.publish(StatusStopped, attempt, err)
				sendFirst(err)
				return
			}
			if !firstDone {
				// tl2188r2: a transient first-dial failure (production shape:
				// handshake EOF 45ms in, 18:27:15 desktop.log) gets a couple of
				// quick retries before the stop — the user would otherwise have
				// to manually reconnect for a blip the NAS side recovers from
				// instantly. Auth/host-key failures never reach this branch.
				if attempt < initialDialAttempts-1 {
					c.logRemote(slog.LevelWarn, "remote: initial dial failed, retrying (transient)", "attempt", attempt, "elapsed_ms", elapsed.Milliseconds(), "error", err.Error())
					attempt++
					if !c.sleepBackoff(ctx, attempt) {
						c.publish(StatusStopped, attempt, ctx.Err())
						return
					}
					continue
				}
				// Retries exhausted: report it so callers get immediate
				// feedback instead of a silent retry loop.
				c.logRemote(slog.LevelWarn, "remote: initial dial failed, stopping", "attempt", attempt, "elapsed_ms", elapsed.Milliseconds(), "error", err.Error())
				c.publish(StatusStopped, attempt, err)
				sendFirst(err)
				return
			}
			c.logRemote(slog.LevelWarn, "remote: dial failed", "attempt", attempt, "elapsed_ms", elapsed.Milliseconds(), "error", err.Error())
			attempt++
			if !c.sleepBackoff(ctx, attempt) {
				c.publish(StatusStopped, attempt, ctx.Err())
				return
			}
			continue
		}

		// Connected. Install the connection and attach forwards.
		c.installConn(cl, hops)
		if attempt > 0 {
			c.logRemote(slog.LevelInfo, "remote: connection restored", "attempt", attempt)
		}
		if attachErr := c.forwards.Attach(cl); attachErr != nil {
			c.logRemote(slog.LevelWarn, "remote: forward attach failed (degraded)", "error", attachErr.Error())
			c.publish(StatusDegraded, attempt, attachErr)
		} else {
			c.publish(StatusConnected, attempt, nil)
		}
		sendFirst(nil)

		// Block until the connection dies, ctx ends, or Close.
		sessionStart := c.clock.Now()
		reason, lostErr := c.watch(ctx, cl)
		c.forwards.Detach()
		c.teardownConn()

		if ctx.Err() != nil || reason == watchClosed {
			c.publish(StatusStopped, attempt, ctx.Err())
			return
		}
		// Connection dropped: reconnect. tl2188r2: a session that lived
		// healthily resets the consecutive-failure counter so the backoff
		// ceiling reflects the current network, not the whole day's history.
		if c.clock.Now().Sub(sessionStart) >= c.healthySessionMinOrDefault() {
			attempt = 0
			c.resetPokeFastDeaths()
		}
		sessionElapsed := c.clock.Now().Sub(sessionStart)
		c.logRemote(slog.LevelWarn, "remote: connection lost", "session_elapsed_ms", sessionElapsed.Milliseconds(), "error", remoteErrString(lostErr))
		attempt++
		if reason == watchPoked {
			// tl2188r2: a stale-session poke means the transport is healthy
			// (only the SFTP subsystem died) and an op is actively waiting on
			// this reconnect — redial now instead of riding out a backoff
			// ceiling that production showed exceeding WithSFTP's bounded
			// wait (the 19:02-19:07 error cards).
			//
			// tl2188r4: when the session dies immediately after connect
			// (production 17:14:40-41: session_elapsed_ms=174/185, attempt=20/21)
			// the NAS is killing fresh connections — an unthrottled poke loop
			// becomes a reconnect storm. A session that lived longer (stale
			// SFTP kill, not a crash-loop) still redials immediately (the R2
			// contract).
			//
			// tl2188r5 S2: the R4 fixed floor only paces the FIRST fast death;
			// consecutive crash-loop deaths now escalate exponentially
			// (floor, 2×floor, 4×floor … capped) so a server that keeps
			// killing fresh sessions meets a widening gap instead of a fixed
			// 500ms drum. The 验收口径 (135 轮重连风暴不得复现) is enforced by
			// this ladder together with the WithSFTP stale breaker: each round
			// of the storm either waits longer (dial side) or stops driving
			// reconnects entirely (op side).
			if sessionElapsed < c.pokeCrashLoopThresholdOrDefault() {
				n := c.bumpPokeFastDeaths()
				delay := c.pokeBackoffDelayFor(n)
				c.logRemote(slog.LevelWarn, "remote: poke crash-loop backoff", "fast_deaths", n, "delay_ms", delay.Milliseconds())
				if !c.sleepFor(ctx, delay) {
					c.publish(StatusStopped, attempt, ctx.Err())
					return
				}
			} else {
				// Lived past the crash-loop threshold: not a fast death — the
				// consecutive crash-loop count starts over.
				c.resetPokeFastDeaths()
			}
			continue
		}
		if !c.sleepBackoff(ctx, attempt) {
			c.publish(StatusStopped, attempt, ctx.Err())
			return
		}
	}
}

// remoteErrString renders an error for the log stream, empty when nil.
func remoteErrString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type watchReason int

const (
	watchConnLost watchReason = iota
	watchClosed
	// watchPoked: the supervisor was torn down by a stale-session poke
	// (tl2188), not by a transport-level drop. The transport in this mode is
	// healthy — the NAS killed only the SFTP subsystem — so tl2188r2 skips
	// the crash-loop backoff and redials immediately: an op layer is actively
	// waiting on this reconnect, and production (19:02-19:07 logs) showed the
	// exponential backoff (attempt 5-8 -> 15-60s ceilings) exceeding
	// WithSFTP's 10s bounded wait, turning every heal into a user-visible
	// error card.
	watchPoked
)

// healthySessionMin is the session age above which the reconnect attempt
// counter resets before growing the backoff ceiling (tl2188r2). The counter
// used to be monotonic for the Client's lifetime, so after a day of flapping
// every redial drew from the max (60s) ceiling even after minutes-long
// healthy sessions; production showed poke-driven reconnects stuck 14-58s in
// that backoff. Standard consecutive-failure semantics: a session that lived
// healthily proves the path works and the count starts over.
const healthySessionMin = time.Minute

// healthySessionMinOrDefault allows tests to shorten the reset threshold.
func (c *Client) healthySessionMinOrDefault() time.Duration {
	if c.healthySessionMinOverride > 0 {
		return c.healthySessionMinOverride
	}
	return healthySessionMin
}

// initialDialAttempts bounds the transient-retry loop for the very first
// dial (tl2188r2): production (18:27:15) saw the initial handshake die with
// EOF 45ms in and the supervisor stop, requiring a manual reconnect. A
// transient handshake EOF/reset is worth a couple of quick retries before
// surfacing the stop to the user; auth/host-key failures still stop on the
// first occurrence.
const initialDialAttempts = 3

func (c *Client) watch(ctx context.Context, cl *ssh.Client) (watchReason, error) {
	// Drain any poke left over from a previous generation: a stale-SFTP poke
	// sent while the supervisor was mid-redial must never kill the fresh
	// connection installed since.
	select {
	case <-c.lostPoke:
	default:
	}
	lost := make(chan error, 1)
	go func() {
		lost <- cl.Wait() // always non-nil at disconnect; the signal is the return itself
		close(lost)
	}()

	interval := c.opts.Keepalive.interval()
	misses := 0
	for {
		var tick <-chan time.Time
		if interval > 0 {
			tick = c.clock.After(interval)
		}
		select {
		case <-ctx.Done():
			return watchClosed, nil
		case lostErr, ok := <-lost:
			if !ok {
				lostErr = errors.New("connection wait terminated")
			}
			return watchConnLost, lostErr
		case pokeErr := <-c.lostPoke:
			return watchPoked, pokeErr
		case <-tick:
			if c.keepaliveOK(cl) {
				misses = 0
				continue
			}
			misses++
			if misses >= c.opts.Keepalive.maxMisses() {
				// The transport error channel may not have fired yet; report the
				// keepalive timeouts as the loss reason when it lags.
				select {
				case lostErr, ok := <-lost:
					if !ok {
						lostErr = errors.New("keepalive probe timed out repeatedly")
					}
					return watchConnLost, lostErr
				default:
					return watchConnLost, errors.New("keepalive probe timed out repeatedly")
				}
			}
		}
	}
}

func (c *Client) keepaliveOK(cl *ssh.Client) bool {
	type res struct{ err error }
	ch := make(chan res, 1)
	go func() {
		_, _, err := cl.SendRequest("keepalive@openssh.com", true, nil)
		ch <- res{err}
	}()
	select {
	case <-c.clock.After(c.opts.Keepalive.timeout()):
		return false
	case r := <-ch:
		return r.err == nil
	}
}

// pokeCrashLoopFloor is the minimum spacing between consecutive poke-driven
// redials when the session dies immediately after connect (tl2188r4). The
// production shape (17:14:40-41 desktop.log) showed session_elapsed_ms=174/185
// — the NAS killed fresh connections 0.17s after dial — and the unthrottled
// poke loop (watchPoked → continue) became a reconnect storm (attempt=20/21).
// A short fixed floor keeps the fast-heal contract for a healthy session
// (which skips this path entirely) while throttling crash-loop redials.
const pokeCrashLoopFloor = 500 * time.Millisecond

// pokeCrashLoopThreshold is the session age below which a poke-driven redial
// is treated as a crash-loop (the NAS is killing fresh connections) and the
// floor applies. Above this threshold, the session was alive long enough to
// be a stale-SFTP kill (not a crash-loop), and the R2 fast-heal contract
// applies (no floor). The production crash-loop shape was 174-185ms; a
// stale-SFTP kill typically happens after seconds or minutes of healthy use.
const pokeCrashLoopThreshold = 2 * time.Second

// pokeCrashLoopThresholdOrDefault allows tests to adjust the threshold;
// 0 uses pokeCrashLoopThreshold.
func (c *Client) pokeCrashLoopThresholdOrDefault() time.Duration {
	if c.pokeCrashLoopThresholdOverride > 0 {
		return c.pokeCrashLoopThresholdOverride
	}
	return pokeCrashLoopThreshold
}

// sleepPokeCrashLoopFloor waits pokeCrashLoopFloor (or the test override),
// returning false if ctx ended during the wait. Used only on the watchPoked
// path when the session died faster than healthySessionMin (the crash-loop
// shape).
//
// tl2188r5 S2: superseded by sleepFor+pokeBackoffDelayFor on the supervisor
// path (exponential escalation); retained because the R4 guard test pins the
// floor shape through it.
func (c *Client) sleepPokeCrashLoopFloor(ctx context.Context) bool {
	d := pokeCrashLoopFloor
	if c.pokeCrashLoopFloorOverride > 0 {
		d = c.pokeCrashLoopFloorOverride
	}
	return c.sleepFor(ctx, d)
}

// sleepFor waits d (or until ctx ends), returning false on cancellation.
func (c *Client) sleepFor(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-c.clock.After(d):
		return true
	}
}

// pokeBackoffCap caps the exponential poke backoff ladder (tl2188r5 S2).
// Beyond this the dial side cannot help — the stale breaker on the op side
// owns the storm.
const pokeBackoffCap = 8 * time.Second

// pokeBackoffDelayFor returns the wait before the next poke-driven redial
// after `death` consecutive crash-loop session deaths: floor × 2^(death-1),
// capped. death=1 reproduces the R4 fixed floor exactly (first fast death
// keeps the R4 pacing contract).
func (c *Client) pokeBackoffDelayFor(death int) time.Duration {
	floor := pokeCrashLoopFloor
	if c.pokeCrashLoopFloorOverride > 0 {
		floor = c.pokeCrashLoopFloorOverride
	}
	capD := pokeBackoffCap
	if c.pokeBackoffCapOverride > 0 {
		capD = c.pokeBackoffCapOverride
	}
	if death < 1 {
		death = 1
	}
	d := floor
	for i := 1; i < death && d < capD; i++ {
		d *= 2
	}
	if d > capD {
		d = capD
	}
	return d
}

// bumpPokeFastDeaths counts one more consecutive crash-loop death (caller in
// the supervise loop, single goroutine — but the lock is free and keeps the
// field consistent with other readers).
func (c *Client) bumpPokeFastDeaths() int {
	c.mu.Lock()
	c.pokeFastDeaths++
	n := c.pokeFastDeaths
	c.mu.Unlock()
	return n
}

func (c *Client) resetPokeFastDeaths() {
	c.mu.Lock()
	c.pokeFastDeaths = 0
	c.mu.Unlock()
}

// staleBreakerThreshold is how many consecutive WithSFTP ops may exhaust the
// full heal budget on one connection before the breaker opens (tl2188r5 S2).
const staleBreakerThreshold = 3

// staleBreakerCooldown is how long the breaker stays open: ops fail fast
// WITHOUT poking, so nothing re-fuels the reconnect loop. Half-open happens
// when the cooldown lapses; the streak only clears on a genuinely successful
// op.
const staleBreakerCooldown = 15 * time.Second

// ErrStaleBreakerOpen is returned by WithSFTP while the stale breaker is
// open (tl2188r5 S2): the server keeps killing SFTP sessions through the
// full heal budget, so automatic heal retries are paused for a short
// cooldown instead of each op re-driving a reconnect (the 135-round storm's
// fuel). The pause self-lifts; retrying after it (or after a manual
// reconnect) is safe.
var ErrStaleBreakerOpen = errors.New("remote: server keeps dropping SFTP sessions; automatic retries paused briefly")

// staleBreakerRemaining reports whether the breaker is open and how long is
// left in the cooldown.
func (c *Client) staleBreakerRemaining() (bool, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.breakerOpenUntil.IsZero() {
		return false, 0
	}
	remaining := c.breakerOpenUntil.Sub(c.clock.Now())
	if remaining <= 0 {
		return false, 0
	}
	return true, remaining
}

// recordStaleFailure counts one more heal-exhausted op and opens the breaker
// at the threshold.
func (c *Client) recordStaleFailure() {
	c.mu.Lock()
	c.staleFailStreak++
	streak := c.staleFailStreak
	threshold := staleBreakerThreshold
	if c.staleBreakerThresholdOverride > 0 {
		threshold = c.staleBreakerThresholdOverride
	}
	opened := false
	if streak >= threshold {
		cooldown := staleBreakerCooldown
		if c.staleBreakerCooldownOverride > 0 {
			cooldown = c.staleBreakerCooldownOverride
		}
		c.breakerOpenUntil = c.clock.Now().Add(cooldown)
		opened = true
	}
	c.mu.Unlock()
	if opened {
		c.logRemote(slog.LevelWarn, "remote: stale breaker open", "streak", streak, "cooldown_ms", c.staleBreakerCooldownOrDefault().Milliseconds())
	}
}

// recordStaleSuccess clears the streak and closes the breaker (any op that
// completed through WithSFTP with fn == nil). This is the ONLY reset path:
// reconnects do not clear the streak because the NAS killer shape reconnects
// successfully between kills (see installConn note).
func (c *Client) recordStaleSuccess() {
	c.mu.Lock()
	changed := c.staleFailStreak != 0 || !c.breakerOpenUntil.IsZero()
	c.staleFailStreak = 0
	c.breakerOpenUntil = time.Time{}
	c.mu.Unlock()
	if changed {
		c.logRemote(slog.LevelInfo, "remote: stale breaker closed (op recovered)")
	}
}

func (c *Client) staleBreakerCooldownOrDefault() time.Duration {
	if c.staleBreakerCooldownOverride > 0 {
		return c.staleBreakerCooldownOverride
	}
	return staleBreakerCooldown
}

func (c *Client) staleBreakerThresholdOrDefault() int {
	if c.staleBreakerThresholdOverride > 0 {
		return c.staleBreakerThresholdOverride
	}
	return staleBreakerThreshold
}

// sleepBackoff waits a full-jitter backoff for attempt, returning false if ctx
// ended during the wait.
func (c *Client) sleepBackoff(ctx context.Context, attempt int) bool {
	ceil := c.opts.Backoff.delay(attempt - 1)
	d := time.Duration(c.rng.Int63n(int64(ceil) + 1))
	select {
	case <-ctx.Done():
		return false
	case <-c.clock.After(d):
		return true
	}
}

func (c *Client) installConn(cl *ssh.Client, hops []*ssh.Client) {
	c.mu.Lock()
	c.ssh = cl
	c.hops = hops
	c.sftp = nil
	c.generation++
	c.mu.Unlock()
	// tl2188r5 S1: pager sessions and dir handles belong to the OLD transport
	// — retire them so the next DirPage starts a fresh listing on the new
	// connection instead of replaying into dead handles.
	c.closeAllPagers()
	// tl2188r5 S2 note: the stale breaker streak is deliberately NOT reset
	// here. The NAS killer shape is "reconnect succeeds, then the fresh
	// session dies again" — resetting on every successful reconnect would
	// make three consecutive heal exhaustions unreachable and the breaker
	// dead code in exactly the storm it exists for. Only a genuinely
	// completed op (recordStaleSuccess) counts as recovery evidence.
}

func (c *Client) teardownConn() {
	c.mu.Lock()
	sftpH, cl, hops := c.sftp, c.ssh, c.hops
	c.sftp, c.ssh, c.hops = nil, nil, nil
	c.mu.Unlock()
	// tl2188r5 S1: same as installConn — the pagers' sessions ride the dying
	// transport.
	c.closeAllPagers()
	if sftpH != nil {
		_ = sftpH.Close()
	}
	if cl != nil {
		_ = cl.Close()
	}
	closeAll(hops)
}

func (c *Client) publish(s Status, attempt int, err error) {
	c.mu.Lock()
	c.status = s
	c.mu.Unlock()
	c.hub.publish(StatusEvent{
		Host:    c.opts.Host.Name,
		Status:  s,
		Attempt: attempt,
		Err:     err,
		At:      c.clock.Now(),
	})
}
