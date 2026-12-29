package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

const (
	tl2577SourceModel = "prov-ds/deepseek-flash"
	tl2577TargetModel = "prov-mimo/mimo-v2.5-pro"
)

type tl2577SwitchFixture struct {
	app      *App
	tab      *WorkspaceTab
	original *control.Controller
}

func newTL2577SwitchFixture(t *testing.T, fast bool) tl2577SwitchFixture {
	t.Helper()
	// The shared fixture publishes its test key with os.Setenv. Restore the prior environment.
	t.Setenv("REASONIX_TEST_KEY", "")
	effortFold1161TestConfig(t)
	t.Setenv("REASONIX_SESSION_STORAGE", config.SessionStorageDualWriteReadV4)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Without a resolver or a per-request provider the old executor declines
	// both overrides. The replacement must obtain its own v4 bridge from boot.
	var opts agent.Options
	var source provider.Provider
	var bridge *control.SessionV4Bridge
	if fast {
		opts.ModelResolver = effortFold1161Resolver(t)
		var err error
		source, err = opts.ModelResolver.Resolve(provider.Selection{Ref: tl2577SourceModel})
		if err != nil {
			t.Fatal(err)
		}
		bridge, err = control.NewSessionV4Bridge(config.SessionStoreDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := bridge.CloseAll(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}

	// Carry a real turn through snapshot and Resume so a rebuild binds the
	// transcript before the production switch writes its metadata.
	sess := agent.NewSession("system")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "before switch"})
	ctrl := control.New(control.Options{
		Executor:    agent.New(source, toolRegistryFor1161(), sess, opts, event.Discard),
		ModelRef:    tl2577SourceModel,
		Label:       "prov-ds",
		Sink:        event.Discard,
		SessionDir:  dir,
		SessionPath: filepath.Join(dir, "switch.jsonl"),
		SessionV4:   bridge,
	})
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab := reloadRuntimeTab(t, app, dir, ctrl)
	tab.Model = tl2577SourceModel
	installNoopRuntimeEvents(app, tab.Sink)
	if fast {
		if _, err := ctrl.BindFreshSessionV4(t.Context(), "switch"); err != nil {
			t.Fatal(err)
		}
	}
	return tl2577SwitchFixture{app: app, tab: tab, original: ctrl}
}

func (f tl2577SwitchFixture) switched(t *testing.T, wantModel, wantEffort string, wantRebuild bool) *control.Controller {
	t.Helper()
	ctrl, ok := f.app.controllerForTab(f.tab).(*control.Controller)
	if !ok || ctrl == nil || ctrl.SessionV4() == nil {
		t.Fatal("switched tab has no live v4 controller")
	}
	if rebuilt := ctrl != f.original; rebuilt != wantRebuild {
		t.Fatalf("controller replaced = %t, want %t", rebuilt, wantRebuild)
	}
	if got := tabModelOf(f.app, f.tab); got != wantModel {
		t.Fatalf("active model = %q, want %q", got, wantModel)
	}
	gotEffort := "auto"
	if effort := tabEffortOf1161(f.app, f.tab); effort != nil && *effort != "" {
		gotEffort = *effort
	}
	if gotEffort != wantEffort {
		t.Fatalf("active effort = %q, want %q", gotEffort, wantEffort)
	}
	return ctrl
}

func TestTL2532ModelFastPersistSessionMetadata(t *testing.T) {
	f := newTL2577SwitchFixture(t, true)
	// DeepSeek max folds to MiMo high. The seed event alone cannot satisfy
	// either the destination model or the destination effort assertion.
	if err := f.app.SetEffortForTab(f.tab.ID, "max"); err != nil {
		t.Fatal(err)
	}
	waitForEffortSettled(t, f.app, f.tab.ID)
	f.switched(t, tl2577SourceModel, "max", false)
	if err := f.app.SetModelForTab(f.tab.ID, tl2577TargetModel); err != nil {
		t.Fatal(err)
	}
	ctrl := f.switched(t, tl2577TargetModel, "high", false)
	assertTL2577Metadata(t, ctrl, tl2577TargetModel, "high", "")
}

func TestTL2532ModelRebuildPersistSessionMetadata(t *testing.T) {
	f := newTL2577SwitchFixture(t, false)
	if err := f.app.SetModelForTab(f.tab.ID, tl2577TargetModel); err != nil {
		t.Fatal(err)
	}
	ctrl := f.switched(t, tl2577TargetModel, "auto", true)
	assertTL2577Metadata(t, ctrl, tl2577TargetModel, "auto", "")
}

func TestTL2532EffortFastPersistSessionMetadata(t *testing.T) {
	f := newTL2577SwitchFixture(t, true)
	if err := f.app.SetEffortForTab(f.tab.ID, "high"); err != nil {
		t.Fatal(err)
	}
	waitForEffortSettled(t, f.app, f.tab.ID)
	ctrl := f.switched(t, tl2577SourceModel, "high", false)
	assertTL2577Metadata(t, ctrl, "", "high", "")
}

func TestTL2532EffortRebuildPersistSessionMetadata(t *testing.T) {
	f := newTL2577SwitchFixture(t, false)
	if err := f.app.SetEffortForTab(f.tab.ID, "high"); err != nil {
		t.Fatal(err)
	}
	waitForEffortSettled(t, f.app, f.tab.ID)
	ctrl := f.switched(t, tl2577SourceModel, "high", true)
	assertTL2577Metadata(t, ctrl, tl2577SourceModel, "high", "")
}
