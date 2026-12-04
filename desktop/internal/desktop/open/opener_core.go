package open

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	ExternalOpenerFileManager = "file-manager"
	ExternalOpenerEditor      = "editor"
	ExternalOpenerTerminal    = "terminal"
	ExternalOpenerCatalogTTL  = 15 * time.Second
)

// ExternalOpenerView is the renderer-safe description of one installed app.
// Target executable paths and launch arguments stay in the native shell so the
// frontend can never turn this feature into an arbitrary command runner.
type ExternalOpenerView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	IconDataURL string `json:"iconDataUrl,omitempty"`
}

// ExternalOpenersView is the complete state for the Codex-style Open control.
type ExternalOpenersView struct {
	Openers           []ExternalOpenerView `json:"openers"`
	Preferred         string               `json:"preferred"`
	WorkspaceOpenable bool                 `json:"workspaceOpenable,omitempty"`
}

type ExternalOpenerSpec struct {
	View       ExternalOpenerView
	Target     string
	LaunchMode string
	IconSource string
}

type externalOpenerCatalogCache struct {
	mu          sync.Mutex
	ttl         time.Duration
	discover    func() []ExternalOpenerSpec
	now         func() time.Time
	loaded      bool
	loadedAt    time.Time
	specs       []ExternalOpenerSpec
	refreshDone chan struct{}
}

var platformExternalOpenerCatalog = newExternalOpenerCatalogCache(ExternalOpenerCatalogTTL, platformExternalOpenerSpecs)

func newExternalOpenerCatalogCache(ttl time.Duration, discover func() []ExternalOpenerSpec) *externalOpenerCatalogCache {
	return &externalOpenerCatalogCache{ttl: ttl, discover: discover, now: time.Now}
}

func cloneExternalOpenerSpecs(specs []ExternalOpenerSpec) []ExternalOpenerSpec {
	return append([]ExternalOpenerSpec(nil), specs...)
}

func (c *externalOpenerCatalogCache) get() []ExternalOpenerSpec {
	for {
		c.mu.Lock()
		now := c.now()
		if c.loaded && now.Sub(c.loadedAt) < c.ttl {
			specs := cloneExternalOpenerSpecs(c.specs)
			c.mu.Unlock()
			return specs
		}
		if done := c.refreshDone; done != nil {
			c.mu.Unlock()
			<-done
			continue
		}

		done := make(chan struct{})
		c.refreshDone = done
		discover := c.discover
		c.mu.Unlock()

		specs := discover()

		c.mu.Lock()
		c.specs = cloneExternalOpenerSpecs(specs)
		c.loaded = true
		c.loadedAt = c.now()
		c.refreshDone = nil
		close(done)
		result := cloneExternalOpenerSpecs(c.specs)
		c.mu.Unlock()
		return result
	}
}

func CachedPlatformExternalOpenerSpecs() []ExternalOpenerSpec {
	return platformExternalOpenerCatalog.get()
}

// StartDetachedExternalOpener reaps the launched process in the background so
// exited children do not pile up as zombies for the desktop app's lifetime.
func StartDetachedExternalOpener(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func ExternalOpenerByID(specs []ExternalOpenerSpec, id string) (ExternalOpenerSpec, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, spec := range specs {
		if spec.View.ID == id {
			return spec, true
		}
	}
	return ExternalOpenerSpec{}, false
}

func ResolveExternalOpener(specs []ExternalOpenerSpec, preferred string) (ExternalOpenerSpec, bool) {
	if spec, ok := ExternalOpenerByID(specs, preferred); ok {
		return spec, true
	}
	for _, spec := range specs {
		if spec.View.Kind == ExternalOpenerFileManager {
			return spec, true
		}
	}
	if len(specs) == 0 {
		return ExternalOpenerSpec{}, false
	}
	return specs[0], true
}

func ExternalOpenerViews(specs []ExternalOpenerSpec) []ExternalOpenerView {
	views := make([]ExternalOpenerView, 0, len(specs))
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		id := strings.ToLower(strings.TrimSpace(spec.View.ID))
		if id == "" || seen[id] || strings.TrimSpace(spec.View.Name) == "" {
			continue
		}
		spec.View.ID = id
		views = append(views, spec.View)
		seen[id] = true
	}
	return views
}

func ExternalOpenerViewsWithIcons(specs []ExternalOpenerSpec) []ExternalOpenerView {
	withIcons := make([]ExternalOpenerSpec, len(specs))
	copy(withIcons, specs)
	for i := range withIcons {
		withIcons[i].View.IconDataURL = externalOpenerIconDataURL(withIcons[i])
	}
	return ExternalOpenerViews(withIcons)
}

// open.ExternalOpenerWorkingDirectory returns a valid directory for process launch.
// Editors still receive the original file path as an argument; only the
// process CWD changes when the requested path is a regular file.
func ExternalOpenerWorkingDirectory(path string) string {
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		return filepath.Dir(path)
	}
	return path
}

func ExternalOpenerLaunchPath(spec ExternalOpenerSpec, path string) string {
	if spec.View.Kind == ExternalOpenerTerminal || IsTerminalLaunchMode(spec.LaunchMode) {
		return ExternalOpenerWorkingDirectory(path)
	}
	return path
}

func IsTerminalLaunchMode(mode string) bool {
	switch mode {
	case "ghostty", "gnome-terminal", "konsole", "kitty", "alacritty", "cwd", "windows-terminal", "console":
		return true
	default:
		return false
	}
}
