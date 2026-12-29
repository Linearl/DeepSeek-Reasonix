package main

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

type collabPassController struct {
	stubSessionAPI
	path  string
	got   []control.InboxRequest
	after func()
}

func (c *collabPassController) SessionPath() string                { return c.path }
func (*collabPassController) RuntimeStatus() control.RuntimeStatus { return control.RuntimeStatus{} }
func (*collabPassController) InboxSnapshot() sessioninbox.InboxSnapshot {
	return sessioninbox.InboxSnapshot{}
}
func (c *collabPassController) TryEnqueueFollowup(req control.InboxRequest) (sessioninbox.InboxReceipt, error) {
	c.got = append(c.got, req)
	if c.after != nil {
		c.after()
	}
	return sessioninbox.InboxReceipt{}, nil
}

func collabPassFixture(t *testing.T, n int) (*sessionCollabPump, *sessioncollab.MailStore, []*collabPassController, *int) {
	t.Helper()
	home := isolateDesktopUserDirs(t)
	t.Chdir(home)
	if err := os.MkdirAll(filepath.Dir(config.UserConfigPath()), 0700); err != nil {
		t.Fatal(err)
	}
	writeCollabPassFile(t, config.UserConfigPath(), "")
	oldMode := control.CollabInboxMergeMode()
	t.Cleanup(func() { control.SetCollabInboxMergeMode(oldMode) })
	boot.ResetCollabDrainInboxGateForTest()
	t.Cleanup(boot.ResetCollabDrainInboxGateForTest)
	app := &App{tabs: map[string]*WorkspaceTab{}}
	pump := newSessionCollabPump(app)
	app.sessionCollab = pump
	var ctrls []*collabPassController
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("sc_pass%d", i)
		c := &collabPassController{path: sessionFileWithContact(t, home, id, id)}
		app.tabs[id] = &WorkspaceTab{ID: id, Ready: true, Ctrl: c}
		app.tabOrder = append(app.tabOrder, id)
		ctrls = append(ctrls, c)
		t.Cleanup(func() {
			cascadeGrantsMu.Lock()
			delete(cascadeGrants, id)
			cascadeGrantsMu.Unlock()
		})
	}
	calls := 0
	oldLoad, oldDirect := collabLoadForRoot, configLoadForRoot
	t.Cleanup(func() { collabLoadForRoot, configLoadForRoot = oldLoad, oldDirect })
	collabLoadForRoot = func(root string) (*config.Config, *config.CollabSources, error) {
		calls++
		return config.LoadForSessionCollabReadOnly(root)
	}
	configLoadForRoot = func(root string) (*config.Config, error) {
		calls++
		return config.LoadForRootWithoutCredentialsReadOnly(root)
	}
	return pump, sessioncollab.NewSessionMailStore(config.SessionCollabMailDir()), ctrls, &calls
}

func writeCollabPassFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

const passAllow = `[agent]
experimental_collab_admission_gate = true
collab_admission_allow = ["sc_peer"]
collab_admission_deny = ["sc_else"]
collab_inbox_merge = "same_sender"
session_collab_mail_idempotent_default = false
session_collab_background = true
`

func sendCollabPassMail(t *testing.T, mail *sessioncollab.MailStore, i, j int) string {
	t.Helper()
	sent, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_peer", To: fmt.Sprintf("sc_pass%d", i), Body: fmt.Sprintf("message %d", j), Delivery: "followup"})
	if err != nil {
		t.Fatal(err)
	}
	return sent.ID
}

func TestCollabPassLoadCount(t *testing.T) {
	for _, tc := range []struct{ targets, messages int }{{0, 0}, {3, 0}, {1, 4}, {3, 3}} {
		t.Run(fmt.Sprintf("targets=%d/messages=%d", tc.targets, tc.messages), func(t *testing.T) {
			p, mail, ctrls, calls := collabPassFixture(t, tc.targets)
			writeCollabPassFile(t, config.UserConfigPath(), passAllow)
			for round := 1; round <= 2; round++ {
				for i := range ctrls {
					for j := 0; j < tc.messages; j++ {
						sendCollabPassMail(t, mail, i, round*10+j)
					}
				}
				p.drainOnce()
				if *calls != round {
					t.Fatalf("round %d: full loads=%d, want one per round", round, *calls)
				}
				if control.CollabInboxMergeMode() != "same_sender" {
					t.Fatal("merge mode not armed")
				}
				seen := map[string]bool{}
				for i, c := range ctrls {
					if len(c.got) != round*tc.messages {
						t.Fatalf("target %d: got %d", i, len(c.got))
					}
					for _, req := range c.got {
						if seen[req.CollabMsgID] {
							t.Fatalf("duplicate %q", req.CollabMsgID)
						}
						seen[req.CollabMsgID] = true
						if !strings.HasPrefix(req.Submit, "[准入]") || req.CollabMailTo != fmt.Sprintf("sc_pass%d", i) || req.Idempotency != "collab:"+req.CollabMsgID {
							t.Fatalf("wrong destination or key: %+v", req)
						}
						r, ok := mail.DeliveryReceipt(req.CollabMsgID)
						if !ok || r.Outcome != sessioncollab.ReceiptQueuedFollowup || r.To != req.CollabMailTo {
							t.Fatalf("receipt=%+v", r)
						}
					}
				}
			}
		})
	}
}

func TestCollabPassRechecksDenyBeforeNextMessage(t *testing.T) {
	p, mail, ctrls, calls := collabPassFixture(t, 1)
	path := "reasonix.toml"
	writeCollabPassFile(t, path, passAllow)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Same length and timestamp: a stat-only snapshot would keep the allow.
	ctrls[0].after = func() {
		writeCollabPassFile(t, path, strings.Replace(passAllow, "sc_else", "sc_peer", 1))
		if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	first := sendCollabPassMail(t, mail, 0, 1)
	second := sendCollabPassMail(t, mail, 0, 2)
	p.drainOnce()
	if *calls != 2 || len(ctrls[0].got) != 1 || ctrls[0].got[0].CollabMsgID != first {
		t.Fatalf("loads=%d delivered=%v", *calls, ctrls[0].got)
	}
	if r, ok := mail.DeliveryReceipt(second); !ok || r.Outcome != sessioncollab.ReceiptIgnoredAdmission || !strings.Contains(r.Detail, "deny") {
		t.Fatalf("deny must win: %+v", r)
	}
	if got := p.app.DrainSessionCollabMail(); got.Delivered != 0 || got.Refused != 0 {
		t.Fatalf("duplicate settlement: %+v", got)
	}
}

func TestCollabPassGateOffAndLoadFailure(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			p, mail, ctrls, _ := collabPassFixture(t, 1)
			writeCollabPassFile(t, config.UserConfigPath(), strings.Replace(passAllow, "sc_else", "sc_peer", 1))
			if failed {
				control.SetCollabInboxMergeMode("all")
				collabLoadForRoot = func(string) (*config.Config, *config.CollabSources, error) {
					return config.Default(), nil, errors.New("unreadable")
				}
			} else {
				writeCollabPassFile(t, "reasonix.toml", "[agent]\nexperimental_collab_admission_gate = false\n")
			}
			id := sendCollabPassMail(t, mail, 0, 1)
			p.drainOnce()
			if len(ctrls[0].got) != 1 {
				t.Fatal("gate-off path did not deliver")
			}
			req := ctrls[0].got[0]
			if strings.HasPrefix(req.Submit, "[准入]") || req.CollabMsgID != id {
				t.Fatalf("wrong gate or message: %+v", req)
			}
			if failed && (req.Idempotency == "collab:"+id || control.CollabInboxMergeMode() != "all") {
				t.Fatal("load error changed merge mode or disabled dedup")
			}
		})
	}
}

func TestCollabPassRootAndVersionIsolation(t *testing.T) {
	_, _, _, calls := collabPassFixture(t, 0)
	a, b := t.TempDir(), t.TempDir()
	writeCollabPassFile(t, filepath.Join(a, "reasonix.toml"), passAllow)
	pass := &collabConfigPass{}
	first := pass.current(a)
	if !first.gate || !first.detached || first.idempotent || len(first.allow) != 1 {
		t.Fatalf("wrong first snapshot: %+v", first)
	}
	if pass.current(a) != first || *calls != 1 {
		t.Fatal("unchanged read reloaded")
	}
	if other := pass.current(b); other.gate || len(other.allow) != 0 || *calls != 2 {
		t.Fatalf("other root inherited gate or roster: %+v", other)
	}
	writeCollabPassFile(t, config.UserConfigPath(), passAllow)
	if !pass.current(b).gate || *calls != 3 {
		t.Fatal("user settings edit missed")
	}
}

func TestCollabPassReloadDuringParse(t *testing.T) {
	_, _, _, calls := collabPassFixture(t, 0)
	load := collabLoadForRoot
	collabLoadForRoot = func(root string) (*config.Config, *config.CollabSources, error) {
		cfg, consumed, err := load(root)
		if *calls == 1 {
			writeCollabPassFile(t, config.UserConfigPath(), passAllow)
		}
		return cfg, consumed, err
	}
	pass := &collabConfigPass{}
	if !pass.current(".").gate || !pass.current(".").gate || *calls != 2 {
		t.Fatalf("stale value published, calls=%d", *calls)
	}
}

func TestCollabPassABAUsesParsedBytes(t *testing.T) {
	deny := strings.Replace(passAllow, "sc_else", "sc_peer", 1)
	for _, tc := range []struct {
		name, stable, transient string
		delivered               int
	}{
		{"user", deny, passAllow, 0},
		{"project", passAllow, deny, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, mail, ctrls, calls := collabPassFixture(t, 1)
			path := config.UserConfigPath()
			if tc.name == "project" {
				path = "reasonix.toml"
			}
			writeCollabPassFile(t, path, tc.stable)
			load := collabLoadForRoot
			collabLoadForRoot = func(root string) (*config.Config, *config.CollabSources, error) {
				if *calls != 0 {
					return load(root)
				}
				// Both probes see A. The real TOML merge consumes B.
				writeCollabPassFile(t, path, tc.transient)
				cfg, consumed, err := load(root)
				writeCollabPassFile(t, path, tc.stable)
				if err != nil || consumed == nil || len(cfg.Agent.CollabAdmissionDeny) != 1 ||
					(cfg.Agent.CollabAdmissionDeny[0] == "sc_peer") != (tc.transient == deny) {
					t.Fatalf("transient policy was not parsed: %v", err)
				}
				return cfg, consumed, err
			}
			id := sendCollabPassMail(t, mail, 0, 1)
			got := p.app.DrainSessionCollabMail()
			if *calls != 2 || got.Delivered != tc.delivered || got.Refused != 1-tc.delivered || len(ctrls[0].got) != tc.delivered {
				t.Fatalf("loads=%d result=%+v enqueued=%d", *calls, got, len(ctrls[0].got))
			}
			want := sessioncollab.ReceiptIgnoredAdmission
			if tc.delivered == 1 {
				want = sessioncollab.ReceiptQueuedFollowup
			}
			if r, ok := mail.DeliveryReceipt(id); !ok || r.Outcome != want {
				t.Fatalf("wrong settlement for stable policy: %+v", r)
			}
		})
	}
}

func TestCollabPassTransientReadFailureIsNotCached(t *testing.T) {
	for _, scope := range []string{"user", "project"} {
		t.Run(scope, func(t *testing.T) {
			_, _, _, calls := collabPassFixture(t, 0)
			path := config.UserConfigPath()
			if scope == "project" {
				path = "reasonix.toml"
			}
			writeCollabPassFile(t, path, passAllow)
			load := collabLoadForRoot
			collabLoadForRoot = func(root string) (*config.Config, *config.CollabSources, error) {
				if *calls != 0 {
					return load(root)
				}
				// Stat succeeds but ReadFile fails, even as an elevated user.
				// Restore the original before the second probe.
				if err := os.Rename(path, path+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				cfg, consumed, err := load(root)
				if err := os.Rename(path, path+".dir"); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".saved", path); err != nil {
					t.Fatal(err)
				}
				if err != nil || !cfg.HasLoadWarnings() || consumed != nil {
					t.Fatalf("expected successful fallback without a revision: err=%v warnings=%v", err, cfg.LoadWarnings())
				}
				return cfg, consumed, err
			}
			pass := &collabConfigPass{}
			if fallback := pass.current("."); fallback == nil || fallback.gate || pass.settings != nil || pass.probeFailed {
				t.Fatalf("fallback=%+v cached=%v probeFailed=%v", fallback, pass.settings != nil, pass.probeFailed)
			}
			recovered := pass.current(".")
			if recovered == nil || !recovered.gate || pass.current(".") != recovered || *calls != 2 {
				t.Fatalf("same-version recovery=%+v loads=%d", recovered, *calls)
			}
		})
	}
}

func TestCollabPassGateChangesDuringParentRead(t *testing.T) {
	p, mail, _, calls := collabPassFixture(t, 0)
	parent := deliverOnePlain(t, mail, sessioncollab.MailMessage{From: "sc_target", To: "sc_peer", Body: "first"})
	id := deliverOnePlain(t, mail, sessioncollab.MailMessage{From: "sc_peer", To: "sc_target", Body: "reply", ThreadID: parent})
	d, enqueued, _, notes := gateDelivery(t, mail)
	policy := collabTargetPolicy{pass: &collabConfigPass{}, rosterIndex: p.app.collabRosterIndex}
	d.RefreshAdmission = policy.refresh
	d.DeriveHop = func(msg sessioncollab.MailMessage) (int, error) {
		hop, err := p.verifyHop(msg)
		if err != nil {
			t.Fatal(err)
		}
		writeCollabPassFile(t, config.UserConfigPath(), strings.Replace(passAllow, "sc_else", "sc_peer", 1))
		return hop, nil
	}
	got, refused, err := runCollabDelivery(mail, "sc_target", d)
	if err != nil || got != 0 || refused != 1 || len(*enqueued) != 0 || len(*notes) != 0 || *calls != 2 {
		t.Fatalf("loads=%d delivered=%d refused=%d enqueued=%v notices=%v err=%v", *calls, got, refused, *enqueued, *notes, err)
	}
	r, ok := mail.DeliveryReceipt(id)
	if !ok || r.Outcome != sessioncollab.ReceiptIgnoredAdmission {
		t.Fatalf("got %+v", r)
	}
}

func TestCollabPassRechecksFreshMailAfterRender(t *testing.T) {
	_, mail, _, calls := collabPassFixture(t, 0)
	id := deliverOnePlain(t, mail, sessioncollab.MailMessage{From: "sc_peer", To: "sc_target", Body: "new thread"})
	d, enqueued, _, notices := gateDelivery(t, mail)
	policy := collabTargetPolicy{pass: &collabConfigPass{}, rosterIndex: func() map[string]sessioncollab.Identity {
		return map[string]sessioncollab.Identity{}
	}}
	d.RefreshAdmission = policy.refresh
	d.Render = func(msg sessioncollab.MailMessage, _ int) string {
		if policy.roster != nil {
			t.Fatal("gate off must not fetch the roster")
		}
		writeCollabPassFile(t, "reasonix.toml", strings.Replace(passAllow, "sc_else", "sc_peer", 1))
		return msg.Body
	}
	got, refused, err := runCollabDelivery(mail, "sc_target", d)
	if err != nil || got != 0 || refused != 1 || len(*enqueued)+len(*notices) != 0 || *calls != 2 {
		t.Fatalf("loads=%d delivered=%d refused=%d enqueued=%v notices=%v err=%v", *calls, got, refused, *enqueued, *notices, err)
	}
	if r, ok := mail.DeliveryReceipt(id); !ok || r.Outcome != sessioncollab.ReceiptIgnoredAdmission {
		t.Fatalf("wrong settlement: %+v", r)
	}
}

func TestCollabPassGateOffClearsInferredRoute(t *testing.T) {
	_, mail, _, calls := collabPassFixture(t, 0)
	path := config.UserConfigPath()
	writeCollabPassFile(t, path, passAllow)
	id := deliverOnePlain(t, mail, sessioncollab.MailMessage{
		From: "sc_unknown", To: "sc_target", Body: "@sc_target question", Delivery: "steer",
	})
	d, _, _, notices := gateDelivery(t, mail)
	pass := &collabConfigPass{syncMerge: true}
	policy := collabTargetPolicy{pass: pass, rosterIndex: func() map[string]sessioncollab.Identity {
		return map[string]sessioncollab.Identity{}
	}}
	d.RefreshAdmission = policy.refresh
	d.Render = func(msg sessioncollab.MailMessage, _ int) string {
		if policy.settings.idempotent || control.CollabInboxMergeMode() != "same_sender" {
			t.Fatal("initial policy was not applied")
		}
		writeCollabPassFile(t, path, "[agent]\nexperimental_collab_admission_gate = false\ncollab_inbox_merge = \"all\"\n")
		return msg.Body
	}
	// The initial unknown sender with an @ mention would be forced to
	// follow-up. Gate-off must restore steer and drop the policy prefix.
	d.Enqueue = func(msg sessioncollab.MailMessage, body string, force bool) (bool, error) {
		if force || body != msg.Body || policy.settings.gate || !policy.settings.idempotent || control.CollabInboxMergeMode() != "all" {
			t.Fatalf("stale route: force=%v text=%q settings=%+v", force, body, policy.settings)
		}
		return true, nil
	}
	got, refused, err := runCollabDelivery(mail, "sc_target", d)
	if err != nil || got != 1 || refused != 0 || len(*notices) != 0 || *calls != 2 {
		t.Fatalf("loads=%d delivered=%d refused=%d notices=%v err=%v", *calls, got, refused, *notices, err)
	}
	if r, ok := mail.DeliveryReceipt(id); !ok || r.Outcome != sessioncollab.ReceiptInjected {
		t.Fatalf("steer lost on refresh: %+v", r)
	}
}

func TestCollabPassRepeatedEditsLeaveOnlyUnsettledMailPending(t *testing.T) {
	p, mail, ctrls, calls := collabPassFixture(t, 1)
	first := sendCollabPassMail(t, mail, 0, 1)
	second := sendCollabPassMail(t, mail, 0, 2)
	path := config.UserConfigPath()
	ctrls[0].after = func() { writeCollabPassFile(t, path, passAllow) }
	load := collabLoadForRoot
	collabLoadForRoot = func(root string) (*config.Config, *config.CollabSources, error) {
		cfg, consumed, err := load(root)
		switch *calls {
		case 2:
			writeCollabPassFile(t, path, passAllow+"\n")
		case 3:
			writeCollabPassFile(t, path, strings.Replace(passAllow, "sc_else", "sc_peer", 1))
		}
		return cfg, consumed, err
	}
	got := p.app.DrainSessionCollabMail()
	if *calls != 3 || got.Delivered != 1 || got.Refused != 0 || len(got.Targets) != 1 || got.Targets[0].Error != errCollabConfigChanging.Error() {
		t.Fatalf("loads=%d result=%+v", *calls, got)
	}
	if len(ctrls[0].got) != 1 || ctrls[0].got[0].CollabMsgID != first {
		t.Fatalf("stale authorization: %+v", ctrls[0].got)
	}
	if pending, err := mail.Peek("sc_pass0"); err != nil || len(pending) != 1 || pending[0].ID != second {
		t.Fatalf("remaining mail=%v err=%v", pending, err)
	}
	if _, ok := mail.DeliveryReceipt(second); ok {
		t.Fatal("unsettled message already has a receipt")
	}
	got = p.app.DrainSessionCollabMail()
	if *calls != 4 || got.Delivered != 0 || got.Refused != 1 || len(ctrls[0].got) != 1 {
		t.Fatalf("stable retry: loads=%d result=%+v", *calls, got)
	}
	if r, ok := mail.DeliveryReceipt(second); !ok || r.Outcome != sessioncollab.ReceiptIgnoredAdmission {
		t.Fatalf("retry did not apply the final deny: %+v", r)
	}
}

func TestCollabPassProbeFailureUsesLiveSettings(t *testing.T) {
	_, _, _, calls := collabPassFixture(t, 0)
	pass := &collabConfigPass{}
	writeCollabPassFile(t, config.UserConfigPath(), passAllow)
	if !pass.current(".").gate {
		t.Fatal("expected an initial cached policy")
	}
	// An unexpected directory cannot have a regular-file digest. The
	// existing loader ignores the invalid project and keeps user settings.
	if err := os.Mkdir("reasonix.toml", 0700); err != nil {
		t.Fatal(err)
	}
	writeCollabPassFile(t, config.UserConfigPath(), "")
	if pass.current(".").gate || !pass.probeFailed || pass.settings != nil {
		t.Fatal("probe failure reused a cached authorization")
	}
	writeCollabPassFile(t, config.UserConfigPath(), passAllow)
	if !pass.current(".").gate || *calls != 3 {
		t.Fatalf("failed probe must use uncached reads, loads=%d", *calls)
	}
}

func TestCollabPassRecoversAfterLoadError(t *testing.T) {
	_, _, _, calls := collabPassFixture(t, 0)
	writeCollabPassFile(t, config.UserConfigPath(), passAllow)
	pass := &collabConfigPass{}
	first := pass.current(".")
	if !first.gate {
		t.Fatal("expected admission on")
	}
	writeCollabPassFile(t, config.UserConfigPath(), strings.Replace(passAllow, "sc_else", "sc_peer", 1))
	load := collabLoadForRoot
	collabLoadForRoot = func(string) (*config.Config, *config.CollabSources, error) {
		return nil, nil, errors.New("temporary failure")
	}
	fallback := pass.current(".")
	if fallback.gate || fallback.detached || !fallback.idempotent || len(fallback.allow)+len(fallback.deny) != 0 {
		t.Fatalf("stale after error: %+v", fallback)
	}
	collabLoadForRoot = load
	recovered := pass.current(".")
	if !recovered.gate || len(recovered.deny) != 1 || recovered.deny[0] != "sc_peer" || *calls != 2 {
		t.Fatalf("recovery: %+v, loads=%d", recovered, *calls)
	}
}

// The runtime counter wraps both pass loaders. A direct config.Load call
// would bypass the counter, so pin the synchronous pump's entry points too.
func TestCollabPassNoUncountedLoads(t *testing.T) {
	for _, path := range []string{"session_collab_pump.go", "session_collab_delivery.go", "session_collab_config_pass.go", "session_collab_admission.go", "session_collab_idle_turn.go", "collab_shims.go", "internal/desktop/session/collab_delivery_core.go"} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name == "CollabOpenDetached" || fn.Name.Name == "collabOpenDetached" {
				continue
			} // separate asynchronous dormant wake and its shim
			ast.Inspect(fn, func(n ast.Node) bool {
				if ident, ok := n.(*ast.Ident); ok && (ident.Name == "collabOpenDetached" || ident.Name == "CollabOpenDetached") {
					t.Errorf("%s: %s re-reads detached settings outside the pass", path, fn.Name)
				}
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				pkg, ok := sel.X.(*ast.Ident)
				if ok && pkg.Name == "config" && strings.HasPrefix(sel.Sel.Name, "Load") {
					t.Errorf("%s: %s bypasses the counted pass loader", path, fn.Name)
				}
				return true
			})
		}
	}
}

func TestCollabPassTracksLastKnownGood(t *testing.T) {
	_, _, _, calls := collabPassFixture(t, 0)
	writeCollabPassFile(t, config.UserConfigPath(), "[broken\n")
	path := config.LastKnownGoodConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	writeCollabPassFile(t, path, passAllow)
	pass := &collabConfigPass{}
	if !pass.current(".").gate || pass.settings != nil {
		t.Fatal("last-known-good settings must be used only for this read")
	}
	writeCollabPassFile(t, path, "[agent]\nexperimental_collab_admission_gate = false\n")
	if pass.current(".").gate || *calls != 2 {
		t.Fatalf("stale recovery settings, loads=%d", *calls)
	}
}
