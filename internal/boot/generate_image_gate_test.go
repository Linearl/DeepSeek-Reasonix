package boot

import (
	"context"
	"fmt"
	"testing"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
)

// A5 pair (tl2473): the lab switch gates generate_image registration. With
// experimental_image_gen off (the default) the tool must not exist in the
// registry at all — the model-visible tool surface stays byte-identical to a
// build without the feature (iron rule 2). With the switch on it registers.
// Break-on-red: removing the switch condition from boot.go turns the
// off-case red; removing the registration turns the on-case red.
func TestGenerateImageGate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		on     bool
		wantIn bool
	}{
		{name: "off_not_registered", on: false, wantIn: false},
		{name: "on_registered", on: true, wantIn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfigHome(t)
			dir := robustTempDir(t)
			t.Chdir(dir)
			writeFile(t, dir, "reasonix.toml", fmt.Sprintf(`
default_model = "test-model"

[desktop]
experimental_image_gen = %v

[[providers]]
name = "test-model"
kind = "boot-token-profile-test"
model = "x"
`, tc.on))
			registerBootTokenProfileTestProvider()
			prov := testutil.NewMock("gate-"+tc.name, testutil.Turn{Text: "done"})
			setBootTokenProfileTestProvider(t, prov)
			ctrl, err := Build(context.Background(), Options{Sink: event.Discard})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			defer ctrl.Close()
			found := false
			for _, e := range ctrl.AllToolContractEntries() {
				if e.Name == "generate_image" {
					found = true
					break
				}
			}
			if found != tc.wantIn {
				state := map[bool]string{true: "on", false: "off"}[tc.on]
				want := map[bool]string{true: "registered", false: "absent"}[tc.wantIn]
				t.Fatalf("switch %s: generate_image %s in the registry, want %s", state, map[bool]string{true: "found", false: "missing"}[found], want)
			}
		})
	}
}
