package config

import "testing"

// Task tl2028 same-mechanism sweep: the official-host API-key requirement must
// cover MiniMax's China endpoint (api.minimax.cn) exactly like the
// international one (api.minimaxi.com) — an official host with a blank
// api_key_env is a config mistake, not an intentional no-auth setup. The
// non-official spelling api.minimax.com stays excluded (reserved for a future
// minimax-branded gateway), and loopback keeps its no-auth exemption.
func TestProviderBaseURLRequiresAPIKeyMiniMaxHosts(t *testing.T) {
	for _, tc := range []struct {
		baseURL string
		want    bool
	}{
		{"https://api.minimaxi.com/v1", true},
		{"https://api.minimax.cn/v1", true}, // task tl2028: China endpoint joins the official list
		{"https://api.minimax.com/v1", false},
		{"https://minimax.cn/v1", false}, // apex stays excluded, mirroring minimaxi.com
		{"http://localhost:8080/v1", false},
	} {
		if got := providerBaseURLRequiresAPIKey(tc.baseURL); got != tc.want {
			t.Errorf("providerBaseURLRequiresAPIKey(%q) = %v, want %v", tc.baseURL, got, tc.want)
		}
	}
}
