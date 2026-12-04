package open

import (
	"bytes"
	"encoding/json"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func testExternalOpener(id, name, kind string) ExternalOpenerSpec {
	return ExternalOpenerSpec{View: ExternalOpenerView{ID: id, Name: name, Kind: kind}, Target: id}
}

func TestResolveExternalOpenerPrefersInstalledSelection(t *testing.T) {
	specs := []ExternalOpenerSpec{
		testExternalOpener("files", "Files", ExternalOpenerFileManager),
		testExternalOpener("code", "Code", ExternalOpenerEditor),
	}
	got, ok := ResolveExternalOpener(specs, " CODE ")
	if !ok || got.View.ID != "code" {
		t.Fatalf("ResolveExternalOpener = (%+v, %v), want installed code", got, ok)
	}
}

func TestResolveExternalOpenerFallsBackAcrossOperatingSystems(t *testing.T) {
	specs := []ExternalOpenerSpec{
		testExternalOpener("files", "Files", ExternalOpenerFileManager),
		testExternalOpener("code", "Code", ExternalOpenerEditor),
	}
	got, ok := ResolveExternalOpener(specs, "finder")
	if !ok || got.View.ID != "files" {
		t.Fatalf("ResolveExternalOpener unavailable preference = (%+v, %v), want file manager fallback", got, ok)
	}
}

func TestExternalOpenerViewsAreStableAndDeduplicated(t *testing.T) {
	specs := []ExternalOpenerSpec{
		testExternalOpener("code", "VS Code", ExternalOpenerEditor),
		testExternalOpener("CODE", "Duplicate", ExternalOpenerEditor),
		testExternalOpener("", "Invalid", ExternalOpenerEditor),
	}
	want := []ExternalOpenerView{{ID: "code", Name: "VS Code", Kind: ExternalOpenerEditor}}
	if got := ExternalOpenerViews(specs); !reflect.DeepEqual(got, want) {
		t.Fatalf("ExternalOpenerViews = %+v, want %+v", got, want)
	}
}

func TestExternalOpenerCatalogCachesUntilTTLExpires(t *testing.T) {
	now := time.Unix(100, 0)
	discoveryCalls := 0
	cache := newExternalOpenerCatalogCache(15*time.Second, func() []ExternalOpenerSpec {
		discoveryCalls++
		return []ExternalOpenerSpec{testExternalOpener("code", "Code", ExternalOpenerEditor)}
	})
	cache.now = func() time.Time { return now }

	first := cache.get()
	first[0].View.Name = "mutated"
	if got := cache.get(); discoveryCalls != 1 || got[0].View.Name != "Code" {
		t.Fatalf("fresh cache = (%d calls, %+v), want one isolated discovery result", discoveryCalls, got)
	}

	now = now.Add(15 * time.Second)
	if got := cache.get(); discoveryCalls != 2 || got[0].View.Name != "Code" {
		t.Fatalf("expired cache = (%d calls, %+v), want a refreshed result", discoveryCalls, got)
	}
}

func TestExternalOpenerCatalogCoalescesConcurrentRefreshes(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var callsMu sync.Mutex
	discoveryCalls := 0
	cache := newExternalOpenerCatalogCache(time.Minute, func() []ExternalOpenerSpec {
		callsMu.Lock()
		discoveryCalls++
		callsMu.Unlock()
		close(started)
		<-release
		return []ExternalOpenerSpec{testExternalOpener("code", "Code", ExternalOpenerEditor)}
	})

	const callers = 8
	results := make(chan []ExternalOpenerSpec, callers)
	for range callers {
		go func() { results <- cache.get() }()
	}
	<-started
	close(release)
	for range callers {
		if got := <-results; len(got) != 1 || got[0].View.ID != "code" {
			t.Fatalf("coalesced cache result = %+v, want code", got)
		}
	}
	callsMu.Lock()
	defer callsMu.Unlock()
	if discoveryCalls != 1 {
		t.Fatalf("concurrent discovery calls = %d, want 1", discoveryCalls)
	}
}

func BenchmarkExternalOpenerCatalogCacheHit(b *testing.B) {
	cache := newExternalOpenerCatalogCache(time.Minute, func() []ExternalOpenerSpec {
		return []ExternalOpenerSpec{testExternalOpener("code", "Code", ExternalOpenerEditor)}
	})
	cache.get()
	b.ResetTimer()
	for b.Loop() {
		cache.get()
	}
}

func TestPlatformExternalOpenersHaveUniqueSafeIds(t *testing.T) {
	specs := platformExternalOpenerSpecs()
	if len(specs) == 0 {
		t.Fatal("platformExternalOpenerSpecs returned no fallback opener")
	}
	views := ExternalOpenerViews(specs)
	if len(views) != len(specs) {
		t.Fatalf("platform opener ids are invalid or duplicated: specs=%+v views=%+v", specs, views)
	}
	if _, ok := ResolveExternalOpener(specs, "definitely-not-installed"); !ok {
		t.Fatal("platform opener list has no usable fallback")
	}
}

func TestExternalOpenerLaunchPathUsesParentForTerminalFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.md")
	if err := os.WriteFile(path, []byte("report"), 0o600); err != nil {
		t.Fatal(err)
	}

	terminal := ExternalOpenerSpec{View: ExternalOpenerView{Kind: ExternalOpenerTerminal}, LaunchMode: "application"}
	if got := ExternalOpenerLaunchPath(terminal, path); got != dir {
		t.Fatalf("terminal launch path = %q, want parent directory %q", got, dir)
	}
	editor := ExternalOpenerSpec{View: ExternalOpenerView{Kind: ExternalOpenerEditor}, LaunchMode: "application"}
	if got := ExternalOpenerLaunchPath(editor, path); got != path {
		t.Fatalf("editor launch path = %q, want file %q", got, path)
	}
}

func TestExternalOpenerIconFileDataURLAcceptsBoundedImages(t *testing.T) {
	path := filepath.Join(t.TempDir(), "icon.png")
	if err := os.WriteFile(path, []byte("png-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := externalOpenerIconFileDataURL(path)
	if !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("externalOpenerIconFileDataURL = %q, want PNG data URL", got)
	}
}

func TestExternalOpenerPNGRestoresAlphaFromBlackAndWhiteComposites(t *testing.T) {
	black := []byte{
		0, 0, 0, 255,
		0, 0, 0, 255,
		0, 0, 128, 255,
	}
	white := []byte{
		0, 0, 0, 255,
		255, 255, 255, 255,
		127, 127, 255, 255,
	}
	encoded := externalOpenerPNGFromBGRAComposites(black, white, 3, 1)
	decoded, err := png.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	want := []color.NRGBA{
		{R: 0, G: 0, B: 0, A: 255},
		{0, 0, 0, 0},
		{R: 255, G: 0, B: 0, A: 128},
	}
	for x, expected := range want {
		got := color.NRGBAModel.Convert(decoded.At(x, 0)).(color.NRGBA)
		if got != expected {
			t.Fatalf("pixel %d = %#v, want %#v", x, got, expected)
		}
	}
}

func TestExternalOpenerViewIconIsBackwardCompatible(t *testing.T) {
	withoutIcon, err := json.Marshal(ExternalOpenerView{ID: "vscode", Name: "VS Code", Kind: ExternalOpenerEditor})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutIcon), "iconDataUrl") {
		t.Fatalf("empty optional icon should be omitted: %s", withoutIcon)
	}
	withIcon, err := json.Marshal(ExternalOpenerView{ID: "vscode", Name: "VS Code", Kind: ExternalOpenerEditor, IconDataURL: "data:image/png;base64,AA=="})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withIcon), `"iconDataUrl":"data:image/png;base64,AA=="`) {
		t.Fatalf("native icon missing from JSON contract: %s", withIcon)
	}

	withoutCapability, err := json.Marshal(ExternalOpenersView{Openers: []ExternalOpenerView{}, Preferred: "finder"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutCapability), "workspaceOpenable") {
		t.Fatalf("false workspace capability should be omitted for old readers: %s", withoutCapability)
	}
	withCapability, err := json.Marshal(ExternalOpenersView{
		Openers:           []ExternalOpenerView{},
		Preferred:         "finder",
		WorkspaceOpenable: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withCapability), `"workspaceOpenable":true`) {
		t.Fatalf("workspace capability missing from JSON contract: %s", withCapability)
	}
	var oldReader struct {
		Openers   []ExternalOpenerView `json:"openers"`
		Preferred string               `json:"preferred"`
	}
	if err := json.Unmarshal(withCapability, &oldReader); err != nil || oldReader.Preferred != "finder" || oldReader.Openers == nil {
		t.Fatalf("old reader rejected additive workspace capability: reader=%+v err=%v", oldReader, err)
	}
}
