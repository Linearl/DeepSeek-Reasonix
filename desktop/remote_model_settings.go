package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"reasonix/internal/config"
)

type remoteModelSettingsStatus struct {
	config.ModelSettingsOwnership
	Version           int      `json:"version"`
	Revision          string   `json:"revision"`
	Model             string   `json:"model"`
	SessionPath       string   `json:"sessionPath"`
	OwnedRevisions    []string `json:"ownedRevisions"`
	UnversionedOwners bool     `json:"unversionedOwners"`
}

func credentialProxyScope(host, workspace string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%s%s", len(host), host, workspace))
	return hex.EncodeToString(sum[:])
}



// Each model has its own immutable tunnel token. Provider names are stable
// across revisions; only the virtual credentials and resolver content change.
func remoteSnapshotProviderName(provider, model string) string {
	sum := sha256.Sum256([]byte(model))
	return provider + "-" + hex.EncodeToString(sum[:6])
}







// updateMu serializes reservations; releasing one only needs the route lock.
// Refuse excess candidates without evicting a runtime or an accepted request.
func (p *credentialProxy) validateModelSettingsOfferCapacity(up proxyUpstream) error {
	if up.offerID == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	offers := map[string]bool{}
	for _, route := range p.routes {
		if route.scope != up.scope {
			continue
		}
		if route.holds[up.offerID] {
			return nil
		}
		for id := range route.holds {
			offers[id] = true
		}
	}
	if len(offers) >= 64 {
		return fmt.Errorf("too many unacknowledged model settings offers for this session")
	}
	return nil
}



const remoteModelSettingsUpgradeHint = "saved model settings require a newer remote Serve; upgrade or safely reconnect after its current work finishes"

type remoteModelSettingsRejection struct {
	message string
	// unsupported marks rejections that mean the remote Serve predates the
	// model-settings protocol entirely (no /model-settings route at all).
	unsupported bool
}

func (e *remoteModelSettingsRejection) Error() string { return e.message }

// isRemoteModelSettingsUnsupported reports whether err means the remote Serve
// cannot speak the model-settings protocol, as opposed to refusing a specific
// snapshot (ownership conflicts, busy turns, and other transient rejections).
func isRemoteModelSettingsUnsupported(err error) bool {
	var rejected *remoteModelSettingsRejection
	return errors.As(err, &rejected) && rejected.unsupported
}

func remoteModelSettingsRequest(ctx context.Context, client *http.Client, base, expectedPath string, body any) (remoteModelSettingsStatus, error) {
	var result remoteModelSettingsStatus
	method := http.MethodGet
	var data []byte
	if body != nil {
		method = http.MethodPost
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return result, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, serveURL(base, "/model-settings"), bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	if expectedPath != "" {
		req.Header.Set(expectedSessionPathHeader, expectedPath)
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return result, &remoteModelSettingsRejection{message: remoteModelSettingsUpgradeHint, unsupported: true}
	}
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return result, &remoteModelSettingsRejection{message: fmt.Sprintf("remote model settings status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))}
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		// Older Serves answer unknown routes with the HTML index; classify that
		// document response as an unsupported model-settings protocol.
		if trimmed := bytes.TrimSpace(payload); len(trimmed) > 0 && trimmed[0] == '<' {
			return result, &remoteModelSettingsRejection{message: remoteModelSettingsUpgradeHint, unsupported: true}
		}
		return result, fmt.Errorf("decode remote model settings status: %w", err)
	}
	if result.Version != 1 {
		return result, fmt.Errorf("remote Serve does not support immutable model settings")
	}
	return result, nil
}





func applyRemoteModelSettingsSnapshot(ctx context.Context, client *http.Client, base, expectedPath, remoteRef string, bundle *config.ModelRuntimeSettings, status remoteModelSettingsStatus) (remoteModelSettingsStatus, error) {
	var err error
	if status.Revision != bundle.Revision || status.Model != remoteRef {
		body := map[string]any{"version": 1, "ref": remoteRef, "settings": bundle}
		status, err = remoteModelSettingsRequest(ctx, client, base, expectedPath, body)
		if err != nil {
			readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			observed, readErr := remoteModelSettingsRequest(readCtx, client, base, expectedPath, nil)
			if readErr != nil {
				return status, err
			}
			if observed.Revision != bundle.Revision || observed.Model != remoteRef {
				return observed, err
			}
			status = observed
		}
	}
	if status.Revision != bundle.Revision || status.Model != remoteRef {
		return status, fmt.Errorf("remote model settings acknowledgement did not match the submitted snapshot")
	}
	return status, nil
}
