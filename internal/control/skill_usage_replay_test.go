package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/skill"
)

func TestSkillUsageParkRestart(t *testing.T) {
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "REASONIX_HOME", "REASONIX_STATE_HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(key, home)
	}
	const path = ".reasonix/skills/syn-guide.md"
	const content = "---\ndescription: inline\n---\nparked-fixture"
	writeControlSkill(t, root, path, content)
	store := func() *skill.Store {
		s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
		s.ConfigureUsage(dir, "desktop")
		return s
	}
	calls := func(s *skill.Store) []skill.UsageRecord {
		t.Helper()
		r, err := s.UsageHistory(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		var result []skill.UsageRecord
		for _, row := range r.Items {
			if row.Name == "syn-guide" {
				result = append(result, row.Calls...)
			} else if len(row.Calls) > 0 {
				t.Fatal("misattributed to replacement")
			}
		}
		return result
	}
	h := newTL1357bHarness(t)
	h.c.skills.store = store()
	h.startBlockingTurn(t)
	defer h.releaseTurn()
	go h.c.SubmitDisplay("/syn-guide", "/syn-guide")
	deadline := time.Now().Add(inboxDispatchTestTimeout)
	for len(h.manifestItems(t)) != 1 {
		if time.Now().After(deadline) {
			t.Fatal("park failed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := calls(h.c.skills.store); len(got) != 0 {
		t.Fatalf("park counted %+v", got)
	}
	h.c.Close()
	h.c.autosaveWG.Wait()
	h.releaseTurn()
	h.waitTurnDone(t)
	if err := os.Remove(filepath.Join(root, path)); err != nil {
		t.Fatal(err)
	}
	s := store()
	c := New(Options{Runner: h.runner, Sink: event.Discard, SkillStore: s, SessionDir: h.dir, SessionPath: filepath.Join(h.dir, "session.jsonl")})
	t.Cleanup(func() { c.Close(); c.autosaveWG.Wait() })
	st, err := c.ensureInbox()
	if err != nil {
		t.Fatal(err)
	}
	items := st.Snapshot().Items
	if len(items) != 1 {
		t.Fatal("lost parked row")
	}
	id := items[0].ID
	_, env, err := st.ReadItem(id)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.RetryInboxItemPassive(id); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = c.RunInboxTurn(ctx, id); err != nil {
		t.Fatal(err)
	}
	h.waitDispatch(t, "parked-fixture")
	first := calls(s)
	if len(first) != 1 || first[0].Result != "loaded" || first[0].Entry != "slash" || first[0].Trigger != "explicit" {
		t.Errorf("actual retry %+v", first)
	}
	// A duplicate delivery of this persisted envelope must use the same invocation ID.
	duplicate, block, err := c.prepareInboxRun(id, env)
	if err != nil || block != "" {
		t.Fatalf("duplicate: %s %v", block, err)
	}
	if err = duplicate(ctx); err != nil {
		t.Fatal(err)
	}
	h.waitDispatch(t, "parked-fixture")
	if got := calls(s); len(got) != 1 || len(first) != 1 || got[0].ID != first[0].ID {
		t.Errorf("duplicate replay %+v", got)
	}
	writeControlSkill(t, root, path, content)
	c.Submit("/syn-guide")
	h.waitDispatch(t, "parked-fixture")
	waitIdle(t, c)
	got := calls(s)
	if len(got) != 2 || got[0].ID == got[1].ID {
		t.Errorf("two independent requests %+v", got)
	}
}

func TestSkillUsageInboxDelivery(t *testing.T) {
	for _, kind := range []string{"steer", "merged", "edited", "structured"} {
		t.Run(kind, func(t *testing.T) {
			home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("REASONIX_HOME", home)
			t.Setenv("REASONIX_STATE_HOME", home)
			writeControlSkill(t, root, ".reasonix/skills/syn-guide.md", "---\ndescription: inline\n---\nfixture")
			s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
			s.ConfigureUsage(dir, "desktop")
			h := newTL1357bHarness(t)
			c := h.c
			c.skills.store = s
			st, err := c.ensureInbox()
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			want := 2
			if kind == "structured" {
				chip := InvocationRequest{Name: "syn-guide", Kind: "skill"}
				rec, err := c.EnqueueInbox(InboxRequest{Submit: "fixture", Invocations: []InvocationRequest{chip, chip}})
				if err != nil {
					t.Fatal(err)
				}
				_, env, err := st.ReadItem(rec.ItemID)
				if err != nil {
					t.Fatal(err)
				}
				if err = c.RunInboxTurn(ctx, rec.ItemID); err != nil {
					t.Fatal(err)
				}
				run, block, err := c.prepareInboxRun(rec.ItemID, env)
				if err != nil || block != "" {
					t.Fatal(err, block)
				}
				if err = run(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				h.startBlockingTurn(t)
				defer h.releaseTurn()
				var metas []sessioninbox.InboxItemMeta
				var envs []sessioninbox.PromptEnvelope
				count := 1
				if kind == "merged" {
					count = 2
				}
				for range count {
					c.SubmitDisplay("/syn-guide", "/syn-guide")
					deadline := time.Now().Add(inboxDispatchTestTimeout)
					for len(h.manifestItems(t)) != len(metas)+1 && time.Now().Before(deadline) {
						time.Sleep(10 * time.Millisecond)
					}
					items := h.manifestItems(t)
					if len(items) != len(metas)+1 {
						t.Fatal("park not persisted")
					}
					meta := items[len(items)-1]
					metas = append(metas, meta)
					envs = append(envs, h.itemBody(t, meta.ID))
				}
				c.Close()
				h.releaseTurn()
				h.waitTurnDone(t)
				c = New(Options{Runner: h.runner, Sink: event.Discard, SkillStore: s, SessionDir: h.dir, SessionPath: filepath.Join(h.dir, "session.jsonl")})
				t.Cleanup(func() { c.Close(); c.autosaveWG.Wait() })
				st, err = c.ensureInbox()
				if err != nil {
					t.Fatal(err)
				}
				id := metas[0].ID
				switch kind {
				case "merged":
					run, block, err := c.prepareInboxRun(id, mergeInboxEnvelope(metas, envs, CollabInboxMergeAll))
					if err != nil || block != "" {
						t.Fatal(err, block)
					}
					if err = run(ctx); err != nil {
						t.Fatal(err)
					}
				case "steer":
					want = 1
					if err = st.SetState(id, sessioninbox.StateSteerAccepted, ""); err != nil {
						t.Fatal(err)
					}
					for range 2 {
						if _, err = inboxSteerLoaderWithSkills(st, id, s, nil)(); err != nil {
							t.Fatal(err)
						}
					}
				case "edited":
					want = 0
					if _, err = c.UpdateInboxItem(id, "/syn-guide", "ordinary", "ordinary"); err != nil {
						t.Fatal(err)
					}
					_, edited, err := st.ReadItem(id)
					if err != nil {
						t.Fatal(err)
					}
					run, block, err := c.prepareInboxRun(id, edited)
					if err != nil || block != "" {
						t.Fatal(err, block)
					}
					if err = run(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			r, err := s.UsageHistory(dir, nil)
			if err != nil || len(r.Items) != 1 {
				t.Fatal("usage", err)
			}
			if n := len(r.Items[0].Calls); n != want {
				t.Errorf("calls %d, want %d", n, want)
			}
		})
	}
}

func TestSkillUsageStructuredRetryOutcome(t *testing.T) {
	home, dir, root := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	writeControlSkill(t, root, ".reasonix/skills/child.md", "---\ndescription: fixture\nrunAs: subagent\n---\nagent")
	s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	s.ConfigureUsage(dir, "desktop")
	c := historyBackedController(t, nil)
	c.skills.store = s
	runs := 0
	c.skillRunner = func(context.Context, skill.Skill, string, skill.SubagentRunOptions) (string, error) {
		runs++
		if runs == 2 {
			return "", errors.New("fixture failure")
		}
		return "ok", nil
	}
	chip := InvocationRequest{Name: "child", Kind: "subagent"}
	rec, err := c.EnqueueInbox(InboxRequest{Submit: "fixture", Invocations: []InvocationRequest{chip, chip}})
	if err != nil {
		t.Fatal(err)
	}
	_, env, err := c.ReadInboxItem(rec.ItemID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err = c.RunInboxTurn(ctx, rec.ItemID); err == nil || runs != 2 {
		t.Fatalf("original runs %d: %v", runs, err)
	}
	replay, block, err := c.prepareInboxRun(rec.ItemID, env)
	if err != nil || block != "" {
		t.Fatal(err, block)
	}
	if err = replay(ctx); err != nil || runs != 4 {
		t.Fatalf("replay runs %d: %v", runs, err)
	}
	r, err := s.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 2 {
		t.Fatalf("expected 2 calls: %+v %v", r, err)
	}
	first, second := r.Items[0].Calls[0], r.Items[0].Calls[1]
	if first.ID == second.ID || first.Result != "success" || second.Result != "failure" {
		t.Fatalf("retry rewrote outcomes: %+v", r.Items)
	}
}

func TestSkillUsageStructuredSourceReopen(t *testing.T) {
	home, root, dir, sessions := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	const file = ".reasonix/skills/deploy.md"
	const body = "---\ndescription: fixture\nrunAs: subagent\n---\nbody"
	writeControlSkill(t, root, file, body)
	writeControlSkill(t, home, "skills/deploy.md", body)
	open := func() *Controller {
		store := skill.New(skill.Options{ProjectRoot: root, HomeDir: home, ReasonixHomeDir: home, DisableBuiltins: true})
		store.ConfigureUsage(dir, "desktop")
		return New(Options{SessionPath: filepath.Join(sessions, "session.jsonl"), SessionDir: sessions,
			SkillStore: store, Runner: &fakeTurnRunner{}, Sink: event.Discard})
	}
	first := open()
	req := InboxRequest{Idempotency: "same-request", Submit: "fixture", Invocations: []InvocationRequest{{Name: "deploy", Kind: "subagent"}}}
	rec, err := first.EnqueueInbox(req)
	if err != nil {
		t.Fatal(err)
	}
	sk, ok := first.skills.bySlashName("deploy")
	if !ok || sk.Scope != skill.ScopeProject {
		t.Fatal("project did not win")
	}
	ctx := context.WithValue(context.Background(), inboxInvocationKey{}, rec.ItemID)
	first.skills.invocationOrigin(ctx, sk, 0).Begin(ctx, "slash", true, true)
	if err := skill.FlushUsage(ctx, dir); err != nil {
		t.Fatal(err)
	}
	first.Close()
	first.autosaveWG.Wait()
	if err := os.Remove(filepath.Join(root, file)); err != nil {
		t.Fatal(err)
	}
	next := open()
	t.Cleanup(func() { next.Close(); next.autosaveWG.Wait() })
	if winner, ok := next.skills.bySlashName("deploy"); !ok || winner.Scope != skill.ScopeGlobal {
		t.Fatal("global did not replace project")
	}
	duplicate, err := next.EnqueueInbox(req)
	if err != nil || !duplicate.Idempotent || duplicate.ItemID != rec.ItemID {
		t.Fatalf("duplicate enqueue changed original: %+v %v", duplicate, err)
	}
	if err := next.RunInboxTurn(context.Background(), rec.ItemID); !errors.Is(err, sessioninbox.ErrInvalidState) {
		t.Fatalf("replayed a different origin: %v", err)
	}
	meta, env, err := next.ReadInboxItem(rec.ItemID)
	if err != nil || meta.State != sessioninbox.StateBlocked {
		t.Fatalf("replay was not blocked: %+v %v", meta, err)
	}
	r, err := next.skills.store.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 2 {
		t.Fatalf("history after restart: %+v %v", r, err)
	}
	for _, row := range r.Items {
		if row.Scope == "project" && (len(row.Calls) != 1 || row.Calls[0].Result != "unfinished") ||
			row.Scope == "global" && len(row.Calls) != 0 {
			t.Fatalf("wrong attribution: %+v", row)
		}
	}
	writeControlSkill(t, root, file, body)
	if run, block, err := next.prepareInboxRun(rec.ItemID, env); err != nil || block != "" || run == nil {
		t.Fatalf("restored original blocked: %q %v", block, err)
	}
}

func TestSkillUsageStructuredMerge(t *testing.T) {
	for _, tc := range []struct {
		name, mode    string
		first, legacy bool
	}{
		{"later", CollabInboxMergeAll, false, false},
		{"first", CollabInboxMergeSameSender, true, false},
		{"legacy", CollabInboxMergeSameSender, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			armInboxMerge(t, tc.mode)
			home, root, dir := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("REASONIX_HOME", home)
			t.Setenv("REASONIX_STATE_HOME", home)
			writeControlSkill(t, root, ".reasonix/skills/guide.md", "---\ndescription: fixture\n---\npinned-guide")
			h := newTL1357bHarness(t)
			s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
			s.ConfigureUsage(dir, "desktop")
			h.c.skills.store = s
			if !tc.first {
				enqueueMergeItem(t, h.c, "composer", "separate task")
			}
			var rec sessioninbox.InboxReceipt
			var err error
			if tc.legacy {
				st, openErr := h.c.ensureInbox()
				if openErr != nil {
					t.Fatal(openErr)
				}
				rec, err = st.Enqueue(sessioninbox.EnqueueRequest{Intent: sessioninbox.IntentFollowup, Source: "composer",
					Envelope: sessioninbox.PromptEnvelope{Source: "composer", SubmitText: "chip task", Invocation: &sessioninbox.StructuredInvocation{Name: "guide"}}})
			} else {
				rec, err = h.c.EnqueueInbox(InboxRequest{Source: "composer", Submit: "chip task", Invocations: []InvocationRequest{{Name: "guide", Kind: "skill"}}})
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.first {
				enqueueMergeItem(t, h.c, "composer", "separate task")
			}
			first := h.manifestItems(t)[0]
			if got := h.c.maybeMergeInboxDispatchGroup(first); got.ID != first.ID || len(queuedIDs(h.c)) != 2 {
				t.Fatal("merged a structured task")
			}
			env := h.itemBody(t, rec.ItemID)
			if env.SubmitText != "chip task" {
				t.Fatal("chip applied to unrelated text")
			}
			for range 2 {
				run, block, err := h.c.prepareInboxRun(rec.ItemID, env)
				if err != nil || block != "" {
					t.Fatal(err, block)
				}
				if err = run(context.Background()); err != nil {
					t.Fatal(err)
				}
				h.waitDispatch(t, "pinned-guide")
			}
			r, err := s.UsageHistory(dir, nil)
			if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 1 || r.Items[0].Calls[0].Result != "loaded" {
				t.Fatalf("chip replay: %+v %v", r, err)
			}
		})
	}
}

func TestSkillUsageStructuredSteer(t *testing.T) {
	home, root, dir := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_STATE_HOME", home)
	c, prov, release, done, _ := steerImageFixture(t, "custom/vision-pro")
	writeControlSkill(t, root, ".reasonix/skills/guide.md", "---\ndescription: fixture\n---\nsteer-guide")
	s := skill.New(skill.Options{HomeDir: home, ProjectRoot: root, DisableBuiltins: true})
	s.ConfigureUsage(dir, "desktop")
	c.skills.store = s
	c.Submit("initial turn")
	select {
	case <-prov.started:
	case <-time.After(inboxDispatchTestTimeout):
		t.Fatal("initial turn did not start")
	}
	rec, err := c.EnqueueInbox(InboxRequest{Intent: sessioninbox.IntentSteer, Submit: "chip task", Invocations: []InvocationRequest{{Name: "guide"}}})
	if err != nil {
		t.Fatal(err)
	}
	// tl2680: the inline skill chip no longer degrades — it is admitted
	// mid-turn and the loader expands it with the pump's own composition.
	got, err := c.TrySteerInboxItem(rec.ItemID)
	if err != nil || got.Disposition != sessioninbox.DispositionSteerAccepted {
		t.Fatalf("structured chip disposition = %+v %v, want steer_accepted", got, err)
	}
	meta, env, err := c.ReadInboxItem(rec.ItemID)
	if err != nil || meta.Intent != sessioninbox.IntentSteer || len(env.Invocations) != 1 {
		t.Fatalf("lost structured steer: %+v %v", meta, err)
	}
	release.Do(func() { close(prov.release) })
	if e := waitForDoneWithin(t, done, inboxDispatchTestTimeout); e.Err != nil {
		t.Fatal(e.Err)
	}
	waitIdle(t, c)
	// 模型侧载荷断言：注入的 user 消息含技能渲染正文（skill-pin 形态）而非
	// 裸斜杠原文——撤 loader 展开后此断言立即红（载荷退回 "chip task"）。
	injected := ""
	if len(prov.requests) >= 2 {
		for _, msg := range prov.requests[len(prov.requests)-1].Messages {
			if msg.Role == provider.RoleUser && strings.Contains(msg.Content, "chip task") {
				injected = msg.Content
			}
		}
	}
	if injected == "" {
		t.Fatalf("expanded steer never reached the provider (%d requests)", len(prov.requests))
	}
	if !strings.Contains(injected, `<skill-pin name="guide">`) || !strings.Contains(injected, "steer-guide") {
		t.Fatalf("injected payload missing rendered skill body: %q", injected)
	}
	r, err := s.UsageHistory(dir, nil)
	if err != nil || len(r.Items) != 1 || len(r.Items[0].Calls) != 1 || r.Items[0].Calls[0].Result != "loaded" {
		t.Fatalf("mid-turn chip failed to load once: %+v %v", r, err)
	}
}
