// Package sshtest is an in-process SSH server for exercising the remote
// module without a real sshd. It supports publickey and password auth, session
// exec with scripted responses, direct-tcpip (for -L forwards), tcpip-forward
// (for -R forwards), and an SFTP subsystem via pkg/sftp's server. It is
// test-only.
package sshtest

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Server is a running in-process SSH server.
type Server struct {
	Addr          string
	HostKey       ssh.Signer
	config        *ssh.ServerConfig
	listener      net.Listener
	execFunc      func(cmd string) (stdout string, stderr string, exit int)
	sftpRoot      string
	enableSFT     bool
	slowReaddir   time.Duration
	onSFTPRequest func(typ byte)
	// tl2188r6 fault-injection knobs (see the matching Options fields).
	maxSFTPSessionsPerConn int
	killSFTPOnOpenDir      string
	killSFTPOnOpenDirBare  string
	// tl2188r8 knobs: global (cross-channel) request counters drive the
	// "first k OPENDIRs" / "Nth READDIR" kills from the connection goroutines.
	killSFTPOnOpenDirFirst int
	killSFTPOnReadDirNth   int
	openDirSeen            atomic.Int32
	readDirSeen            atomic.Int32

	// connCount tallies connections that completed the SSH handshake
	// (tl2188r6: the no-storm assertions compare it across page requests).
	connCount atomic.Int32

	mu        sync.Mutex
	conns     []net.Conn
	listeners []net.Listener
	sftpChans []ssh.Channel
	wg        sync.WaitGroup
}

// Options configures a test server.
type Options struct {
	// HostKeys, when non-empty, are offered by the server. The first key is
	// also exposed as Server.HostKey. Empty generates one ed25519 key.
	HostKeys []ssh.Signer
	// Password, when non-empty, enables password auth accepting (any user,
	// this password).
	Password string
	// AuthorizedKey, when set, enables publickey auth accepting this key.
	AuthorizedKey ssh.PublicKey
	// Exec handles `exec` requests; nil => a default echoing the command.
	Exec func(cmd string) (stdout string, stderr string, exit int)
	// SFTPRoot enables the SFTP subsystem rooted at this directory.
	SFTPRoot string
	// SlowReaddir delays every SSH_FXP_NAME reply (readdir entries) by this
	// duration — a slow-NAS simulation (tl2188r3). Setup stays fast because
	// only readdir replies are delayed.
	SlowReaddir time.Duration
	// OnSFTPRequest, when set, is called with the type byte of every
	// client→server SFTP request packet (tl2188r3: pin that listing issues
	// no Stat/Lstat/Readlink requests).
	OnSFTPRequest func(typ byte)
	// MaxSFTPSessionsPerConn, when > 0, caps the number of SFTP subsystem
	// channels a single SSH connection may open: the (N+1)-th `subsystem
	// sftp` request is answered with a failure reply — the client-side shape
	// is "subsystem request failed", before any SFTP byte flows. A general
	// server-budget knob (tl2188r6 ruled this shape OUT for the NAS — the
	// matrix showed a second channel on the shared connection works — but it
	// stays available as the session-stage failure injector).
	MaxSFTPSessionsPerConn int
	// KillSFTPOnOpenDir, when non-empty, closes an SFTP channel the moment
	// an SSH_FXP_OPENDIR for exactly this path arrives, before any reply
	// (tl2188r6: the UGREEN NAS shape — specific paths kill the sftp-server
	// process on first touch; other paths and the transport are unaffected).
	// The client-side symptom is the production one: a clean EOF while
	// waiting for the reply header ("read header: EOF"). "" disables.
	KillSFTPOnOpenDir string
	// KillSFTPOnOpenDirFirst, when > 0, closes the SFTP channel on each of
	// the FIRST k OPENDIR requests across all channels, then stops killing
	// (tl2188r8: the intermittent shape behind the 0214 relapse — the server
	// kills a burst of fresh subsystem sessions right after a restore and
	// then settles; the bounded-rebuild pin needs a fault that clears so the
	// rebuild can eventually succeed). Counting is global across channels so
	// the client's pager rebuilds (each on a fresh channel) still see the
	// fault. 0 disables; mutually exclusive with KillSFTPOnOpenDir.
	KillSFTPOnOpenDirFirst int
	// KillSFTPOnReadDirNth, when > 0, closes the SFTP channel carrying the
	// Nth SSH_FXP_READDIR request, before any reply (tl2188r8: the
	// continuation-page EOF shape — page 1 succeeds, the SECOND page's
	// READDIR dies with "connection lost: read header: EOF" while the
	// transport stays up, and the pager has already delivered entries so the
	// R7 first-touch heal gate (Delivered==0) never opens). Only that one
	// request's channel dies; later READDIRs (on rebuilt channels) pass.
	// Counting is global across channels. 0 disables.
	KillSFTPOnReadDirNth int
	// KillSFTPOnOpenDirBare, when non-empty, closes an SFTP channel on an
	// OPENDIR whose path EXACTLY equals this value WITHOUT a trailing slash
	// (tl2188r9: the same-window-triple NAS shape — the bare OPENDIR of the
	// directory dies while the trailing-slash OPENDIR of the SAME directory
	// lives; measured 22s apart, bare → slash → bare). The trailing-slash
	// form of the same path is deliberately untouched so the client's
	// equivalent-form fallback can succeed. Per-channel one-shot. ""
	// disables; use alone (mutually exclusive with KillSFTPOnOpenDir).
	KillSFTPOnOpenDirBare string
}

// ConnCount reports how many connections have completed the SSH handshake
// since the server started (tl2188r6 no-storm pin: a page request may dial
// at most one dedicated connection, and repeated failures must not dial
// more).
func (s *Server) ConnCount() int {
	return int(s.connCount.Load())
}

// Start launches a server on 127.0.0.1:0.
func Start(t *testing.T, opts Options) *Server {
	t.Helper()
	hostKeys := opts.HostKeys
	if len(hostKeys) == 0 {
		hostKey, err := generateHostKey()
		if err != nil {
			t.Fatalf("host key: %v", err)
		}
		hostKeys = []ssh.Signer{hostKey}
	}
	cfg := &ssh.ServerConfig{}
	for _, hostKey := range hostKeys {
		if hostKey == nil {
			t.Fatal("host key must not be nil")
		}
		cfg.AddHostKey(hostKey)
	}
	if opts.Password != "" {
		cfg.PasswordCallback = func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == opts.Password {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		}
	}
	if opts.AuthorizedKey != nil {
		want := opts.AuthorizedKey.Marshal()
		cfg.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if string(key.Marshal()) == string(want) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unknown key")
		}
	}
	if opts.Password == "" && opts.AuthorizedKey == nil {
		cfg.NoClientAuth = true
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &Server{
		Addr:                   ln.Addr().String(),
		HostKey:                hostKeys[0],
		config:                 cfg,
		listener:               ln,
		execFunc:               opts.Exec,
		sftpRoot:               opts.SFTPRoot,
		enableSFT:              opts.SFTPRoot != "",
		slowReaddir:            opts.SlowReaddir,
		onSFTPRequest:          opts.OnSFTPRequest,
		maxSFTPSessionsPerConn: opts.MaxSFTPSessionsPerConn,
		killSFTPOnOpenDir:      opts.KillSFTPOnOpenDir,
		killSFTPOnOpenDirBare:  opts.KillSFTPOnOpenDirBare,
		killSFTPOnOpenDirFirst: opts.KillSFTPOnOpenDirFirst,
		killSFTPOnReadDirNth:   opts.KillSFTPOnReadDirNth,
	}
	s.wg.Add(1)
	go s.serve()
	t.Cleanup(s.Close)
	return s
}

// SetOnSFTPRequest installs the per-packet request observer after Start
// (tl2188r7: the R7 pins share one Server per test and count REALPATH /
// OPENDIR / INIT traffic without routing the callback through Options).
func (s *Server) SetOnSFTPRequest(fn func(typ byte)) {
	s.mu.Lock()
	s.onSFTPRequest = fn
	s.mu.Unlock()
}

// onSFTPRequestSnapshot reads the observer under the lock (wrapSFTPChannel
// runs on the connection goroutines; the R7 pins may set the observer after
// Start).
func (s *Server) onSFTPRequestSnapshot() func(typ byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.onSFTPRequest
}

// Close stops the server and all active connections.
func (s *Server) Close() {
	_ = s.listener.Close()
	s.mu.Lock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	for _, ln := range s.listeners {
		_ = ln.Close()
	}
	s.conns = nil
	s.listeners = nil
	s.mu.Unlock()
	s.wg.Wait()
}

// DropConnections closes every currently-open client connection without
// stopping the server, simulating a network drop so a supervised Client must
// reconnect.
func (s *Server) DropConnections() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

// KillSFTPSessions closes only the SFTP subsystem channels, leaving the SSH
// transports up. This models the tl2188 stale-session failure mode: a NAS
// sshd kills the sftp subsystem (or a session-level watchdog reaps it) while
// the transport keeps passing keepalives, so the client's supervisor never
// sees a disconnect but every SFTP request now fails with the pkg/sftp
// connection-lost family.
func (s *Server) KillSFTPSessions() {
	s.mu.Lock()
	chans := s.sftpChans
	s.sftpChans = nil
	s.mu.Unlock()
	for _, ch := range chans {
		_ = ch.Close()
	}
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		nConn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns = append(s.conns, nConn)
		s.mu.Unlock()
		s.wg.Go(func() {
			s.handleConn(nConn)
		})
	}
}

func (s *Server) handleConn(nConn net.Conn) {
	sshConn, chans, reqs, err := ssh.NewServerConn(nConn, s.config)
	if err != nil {
		return
	}
	defer sshConn.Close()
	s.connCount.Add(1)
	// Per-connection SFTP channel budget (tl2188r6 MaxSFTPSessionsPerConn).
	// Sessions open on goroutines, hence the atomic.
	var sftpSessions atomic.Int32
	go s.handleGlobalRequests(sshConn, reqs)
	for newCh := range chans {
		switch newCh.ChannelType() {
		case "session":
			go s.handleSession(newCh, &sftpSessions)
		case "direct-tcpip":
			go s.handleDirectTCPIP(newCh)
		default:
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (s *Server) handleGlobalRequests(conn *ssh.ServerConn, reqs <-chan *ssh.Request) {
	for req := range reqs {
		switch req.Type {
		case "keepalive@openssh.com":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "tcpip-forward":
			s.handleTCPIPForward(conn, req)
		case "cancel-tcpip-forward":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func (s *Server) handleSession(newCh ssh.NewChannel, sftpSessions *atomic.Int32) {
	ch, reqs, err := newCh.Accept()
	if err != nil {
		return
	}
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "exec":
			cmd := parseStringPayload(req.Payload)
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			s.runExec(ch, cmd)
			return
		case "subsystem":
			name := parseStringPayload(req.Payload)
			if name == "sftp" && s.enableSFT {
				// tl2188r6: a per-connection SFTP channel budget. A request
				// past the cap gets the same failure reply a server gives
				// for an unknown subsystem — the client-side shape is
				// "subsystem request failed", before any SFTP byte flows.
				if s.maxSFTPSessionsPerConn > 0 && sftpSessions.Add(1) > int32(s.maxSFTPSessionsPerConn) {
					if req.WantReply {
						_ = req.Reply(false, nil)
					}
					continue
				}
				if req.WantReply {
					_ = req.Reply(true, nil)
				}
				s.runSFTP(ch)
				return
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		case "shell", "pty-req", "env":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func (s *Server) runExec(ch ssh.Channel, cmd string) {
	stdout, stderr, exit := "", "", 0
	if s.execFunc != nil {
		stdout, stderr, exit = s.execFunc(cmd)
	} else {
		stdout = cmd
	}
	_, _ = io.WriteString(ch, stdout)
	if stderr != "" {
		_, _ = io.WriteString(ch.Stderr(), stderr)
	}
	sendExitStatus(ch, exit)
}

func (s *Server) runSFTP(ch ssh.Channel) {
	s.mu.Lock()
	s.sftpChans = append(s.sftpChans, ch)
	s.mu.Unlock()
	ch = s.wrapSFTPChannel(ch)
	var server *sftp.Server
	var err error
	if s.sftpRoot != "" {
		server, err = sftp.NewServer(ch, sftp.WithServerWorkingDirectory(s.sftpRoot))
	} else {
		server, err = sftp.NewServer(ch)
	}
	if err != nil {
		return
	}
	_ = server.Serve()
	_ = server.Close()
}

// handleDirectTCPIP implements -L forwards: dial the requested target and
// splice.
func (s *Server) handleDirectTCPIP(newCh ssh.NewChannel) {
	var payload struct {
		HostToConnect  string
		PortToConnect  uint32
		OriginatorHost string
		OriginatorPort uint32
	}
	if err := ssh.Unmarshal(newCh.ExtraData(), &payload); err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}
	target := net.JoinHostPort(payload.HostToConnect, fmt.Sprintf("%d", payload.PortToConnect))
	dst, err := net.Dial("tcp", target)
	if err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
		return
	}
	ch, reqs, err := newCh.Accept()
	if err != nil {
		_ = dst.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	splice(ch, dst)
}

// handleTCPIPForward implements -R forwards: listen locally on the server and
// open a forwarded-tcpip channel back to the client for each accepted conn.
func (s *Server) handleTCPIPForward(conn *ssh.ServerConn, req *ssh.Request) {
	var payload struct {
		BindAddr string
		BindPort uint32
	}
	if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
		return
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(payload.BindAddr, fmt.Sprintf("%d", payload.BindPort)))
	if err != nil {
		if req.WantReply {
			_ = req.Reply(false, nil)
		}
		return
	}
	boundPort := uint32(ln.Addr().(*net.TCPAddr).Port)
	s.mu.Lock()
	s.listeners = append(s.listeners, ln)
	s.mu.Unlock()
	if req.WantReply {
		_ = req.Reply(true, ssh.Marshal(struct{ Port uint32 }{boundPort}))
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				origPort := uint32(1)
				if ta, ok := c.RemoteAddr().(*net.TCPAddr); ok && ta.Port > 0 {
					origPort = uint32(ta.Port)
				}
				msg := struct {
					ConnHost string
					ConnPort uint32
					OrigHost string
					OrigPort uint32
				}{payload.BindAddr, boundPort, "127.0.0.1", origPort}
				ch, reqs, err := conn.OpenChannel("forwarded-tcpip", ssh.Marshal(msg))
				if err != nil {
					_ = c.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				splice(ch, c)
			}()
		}
	}()
}

func splice(a io.ReadWriteCloser, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); done <- struct{}{} }()
	<-done
	_ = a.Close()
	_ = b.Close()
}

func parseStringPayload(p []byte) string {
	if len(p) < 4 {
		return ""
	}
	n := int(p[0])<<24 | int(p[1])<<16 | int(p[2])<<8 | int(p[3])
	if 4+n > len(p) {
		return ""
	}
	return string(p[4 : 4+n])
}

func sendExitStatus(ch ssh.Channel, code int) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(code)}))
}
