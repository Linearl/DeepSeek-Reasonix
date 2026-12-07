package desktopremote

// model_settings.go — tl2070 波2：远端模型设置快照协议核（Status/request/
// snapshot 应用）自 main（remote_model_settings.go 纯函数段）迁入。
// credentialProxy 方法段（proxyUpstream 依赖）留 main（credProxy 域接缝）。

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

// ModelSettingsUpgradeHint is the stable upgrade guidance attached to
// unsupported-protocol rejections.
const ModelSettingsUpgradeHint = "saved model settings require a newer remote Serve; upgrade or safely reconnect after its current work finishes"


type ModelSettingsStatus struct {
	config.ModelSettingsOwnership
	Version           int      `json:"version"`
	Revision          string   `json:"revision"`
	Model             string   `json:"model"`
	SessionPath       string   `json:"sessionPath"`
	OwnedRevisions    []string `json:"ownedRevisions"`
	UnversionedOwners bool     `json:"unversionedOwners"`
}

func CredentialProxyScope(host, workspace string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%s%s", len(host), host, workspace))
	return hex.EncodeToString(sum[:])
}



// Each model has its own immutable tunnel Token. Provider names are stable
// across revisions; only the virtual credentials and resolver content change.
func SnapshotProviderName(provider, model string) string {
	sum := sha256.Sum256([]byte(model))
	return provider + "-" + hex.EncodeToString(sum[:6])
}







// updateMu serializes reservations; releasing one only needs the route lock.
// Refuse excess candidates without evicting a runtime or an accepted request.

type ModelSettingsRejection struct {
	Message     string
	// Unsupported marks rejections that mean the remote Serve predates the
	// model-settings protocol entirely (no /model-settings route at all).
	Unsupported bool
}

func (e *ModelSettingsRejection) Error() string { return e.Message }

// IsModelSettingsUnsupported reports whether err means the remote Serve
// cannot speak the model-settings protocol, as opposed to refusing a specific
// snapshot (ownership conflicts, busy turns, and other transient rejections).
func IsModelSettingsUnsupported(err error) bool {
	var rejected *ModelSettingsRejection
	return errors.As(err, &rejected) && rejected.Unsupported
}

func ModelSettingsRequest(Ctx context.Context, Client *http.Client, base, expectedPath string, body any) (ModelSettingsStatus, error) {
	var result ModelSettingsStatus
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
	req, err := http.NewRequestWithContext(Ctx, method, ServeURL(base, "/model-settings"), bytes.NewReader(data))
	if err != nil {
		return result, err
	}
	req.Header.Set("Content-Type", "application/json")
	if expectedPath != "" {
		req.Header.Set(ExpectedSessionPathHeader, expectedPath)
	}
	resp, err := Client.Do(req)
	if err != nil {
		return result, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return result, &ModelSettingsRejection{Message: ModelSettingsUpgradeHint, Unsupported: true}
	}
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return result, &ModelSettingsRejection{Message: fmt.Sprintf("remote model settings status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))}
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		// Older Serves answer unknown routes with the HTML index; classify that
		// document response as an unsupported model-settings protocol.
		if trimmed := bytes.TrimSpace(payload); len(trimmed) > 0 && trimmed[0] == '<' {
			return result, &ModelSettingsRejection{Message: ModelSettingsUpgradeHint, Unsupported: true}
		}
		return result, fmt.Errorf("decode remote model settings status: %w", err)
	}
	if result.Version != 1 {
		return result, fmt.Errorf("remote Serve does not support immutable model settings")
	}
	return result, nil
}





func ApplyModelSettingsSnapshot(Ctx context.Context, Client *http.Client, base, expectedPath, remoteRef string, bundle *config.ModelRuntimeSettings, Status ModelSettingsStatus) (ModelSettingsStatus, error) {
	var err error
	if Status.Revision != bundle.Revision || Status.Model != remoteRef {
		body := map[string]any{"version": 1, "ref": remoteRef, "settings": bundle}
		Status, err = ModelSettingsRequest(Ctx, Client, base, expectedPath, body)
		if err != nil {
			readCtx, Cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer Cancel()
			observed, readErr := ModelSettingsRequest(readCtx, Client, base, expectedPath, nil)
			if readErr != nil {
				return Status, err
			}
			if observed.Revision != bundle.Revision || observed.Model != remoteRef {
				return observed, err
			}
			Status = observed
		}
	}
	if Status.Revision != bundle.Revision || Status.Model != remoteRef {
		return Status, fmt.Errorf("remote model settings acknowledgement did not match the submitted snapshot")
	}
	return Status, nil
}
