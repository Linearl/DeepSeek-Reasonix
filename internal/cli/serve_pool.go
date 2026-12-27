package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"reasonix/internal/config"
	"reasonix/internal/i18n"
	"reasonix/internal/secperm"
	"reasonix/internal/servepool"
)

// runServePool hosts the single-entry remote gateway as a standalone CLI
// process (headless Linux/NAS via systemd, #8983 P1b). The gateway serves
// GET /manifest, POST /projects/open and /p/<id>/* routing exactly like the
// desktop-embedded host; project roots come from the same
// desktop-projects.json registry.
func runServePool(addr, tokenFile, token string) int {
	roots := readDesktopProjectRoots()
	// Task 1049: [serve.pool] spawn/idle timeouts, same keys as the desktop
	// embed. A config load failure keeps the pool defaults.
	spawnSeconds, idleSeconds := 0, 0
	if cfg, err := config.Load(); err == nil && cfg != nil {
		spawnSeconds = cfg.Serve.Pool.SpawnTimeoutSeconds
		idleSeconds = cfg.Serve.Pool.IdleTimeoutSeconds
	}
	spawnTimeout, idleTimeout := servepool.PoolTimeoutsFromSeconds(spawnSeconds, idleSeconds)
	mgr, err := servepool.NewManager(servepool.Config{
		ProjectRoots: roots,
		IdleTimeout:  idleTimeout,
		SpawnTimeout: spawnTimeout,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.M.ErrorPrefix, err)
		return 2
	}
	defer mgr.Close()

	gwToken := strings.TrimSpace(token)
	if gwToken == "" && tokenFile != "" {
		if b, err := os.ReadFile(tokenFile); err == nil {
			gwToken = strings.TrimSpace(string(b))
		}
	}
	if gwToken == "" {
		gwToken = loadOrCreateGatewayTokenCLI()
	}
	gw := servepool.NewGateway(mgr, gwToken)
	// tl 1182: mount the task-bus MCP surface when [serve.bus_mcp] is
	// configured, same as the desktop host — the pool gateway becomes the
	// single external MCP entry (per-role bearer auth lives inside the bus
	// handlers; every other path keeps the gateway bearer check).
	if mcpHandler, eventsHandler, busErr := servepool.BusHandlersFromConfig(); busErr != nil {
		fmt.Fprintln(os.Stderr, i18n.M.ErrorPrefix, "bus-mcp disabled by config:", busErr)
	} else if mcpHandler != nil {
		gw.SetBus(mcpHandler, eventsHandler)
		fmt.Printf("bus-mcp mounted on gateway (/mcp, /bus/events)\n")
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, i18n.M.ErrorPrefix, err)
		return 2
	}
	srv := &http.Server{Handler: gw}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()

	fmt.Printf("reasonix serve --pool on http://%s (%d projects)\n", ln.Addr().String(), len(roots))
	fmt.Println("gateway token file: <reasonix home>/gateway-token")
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, i18n.M.ErrorPrefix, err)
		return 2
	}
	return 0
}

// readDesktopProjectRoots reads the desktop sidebar's project registry.
func readDesktopProjectRoots() []string {
	type project struct {
		Root string `json:"root"`
	}
	type projectFile struct {
		Projects []project `json:"projects"`
	}
	home := config.ReasonixHomeDir()
	var saved projectFile
	if data, err := os.ReadFile(filepath.Join(home, "desktop-projects.json")); err == nil {
		_ = json.Unmarshal(data, &saved)
	}
	roots := make([]string, 0, len(saved.Projects))
	seen := map[string]bool{}
	for _, p := range saved.Projects {
		root := filepath.Clean(strings.TrimSpace(p.Root))
		if root == "" || root == "." || seen[root] {
			continue
		}
		seen[root] = true
		roots = append(roots, root)
	}
	return roots
}

// loadOrCreateGatewayTokenCLI reuses the same gateway token file as the
// desktop host so one token works across both hosts on the same machine.
func loadOrCreateGatewayTokenCLI() string {
	path := filepath.Join(config.MemoryUserDir(), "gateway-token")
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); tok != "" {
			return tok
		}
	}
	tok := servepool.RandomToken()
	writeGatewayTokenFileCLI(path, tok)
	return tok
}

// writeGatewayTokenFileCLI writes the token and hardens the file's ACL
// (tl2543, same contract as the desktop-side writeGatewayTokenFile: os.WriteFile's
// 0600 does not tighten a Windows DACL; hardening failures only WARN and
// count, never failing the token write).
func writeGatewayTokenFileCLI(path, tok string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(tok), 0o600)
	secperm.HardenFileBestEffort(secperm.KindGatewayToken, path)
}
