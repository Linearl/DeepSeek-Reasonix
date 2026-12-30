package desktopremote

// inbox.go — tl2083 波3 批3：remote inbox 读取/补投协议核自 main（binds_remote.go
// remoteInboxSnapshot/enqueueRemoteFollowupAt + inbox_app.go wire 类型）迁入。
// ①a 第三批：InboxSnapshotView/InboxItemView/InboxReceiptView 3 类随域漂移
// （main 留别名，models.ts 命名空间登记见 check-bridge-signatures）。
// InvocationRequest 为 main wire 类型不迁——包函数签名收预组 JSON
// （App 壳负责 marshal），零 main 类型依赖。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"reasonix/internal/agent"
	"reasonix/internal/sessioninbox"
)

// ErrFollowupNotSubmitted marks a deterministic non-submit (4xx ≠ timeout):
// the App shell maps it onto the wails-coded inbox_not_submitted error.
var ErrFollowupNotSubmitted = errors.New("inbox_not_submitted")

// InboxSnapshotView is the Wails-facing queue snapshot.
type InboxSnapshotView struct {
	TabID       string          `json:"tabId,omitempty"`
	BindVersion string          `json:"bindVersion,omitempty"`
	Revision    int64           `json:"revision"`
	Paused      bool            `json:"paused"`
	Recovered   bool            `json:"recovered"`
	RecoveredN  int             `json:"recoveredCount,omitempty"`
	SessionPath string          `json:"sessionPath,omitempty"`
	Items       []InboxItemView `json:"items"`
	ItemsCount  int             `json:"itemsCount"`
	Bytes       int64           `json:"bytes"`
	MaxItems    int             `json:"maxItems"`
	MaxBytes    int64           `json:"maxBytes"`
}

// InboxItemView is one queue row.
type InboxItemView struct {
	ID           string `json:"id"`
	OperationKey string `json:"operationKey,omitempty"`
	Intent       string `json:"intent"`
	State        string `json:"state"`
	Preview      string `json:"preview,omitempty"`
	ByteSize     int64  `json:"byteSize,omitempty"`
	Source       string `json:"source,omitempty"`
	BlockReason  string `json:"blockReason,omitempty"`
	CreatedAt    string `json:"createdAt"`
	Position     int    `json:"position"`
}

// InboxReceiptView is returned after durable enqueue/steer.
type InboxReceiptView struct {
	ItemID      string `json:"itemId"`
	Disposition string `json:"disposition"`
	Position    int    `json:"position"`
	Paused      bool   `json:"paused"`
	Idempotent  bool   `json:"idempotent,omitempty"`
	Error       string `json:"error,omitempty"`
}

func SnapshotInboxView(snap sessioninbox.InboxSnapshot) InboxSnapshotView {
	items := make([]InboxItemView, 0, len(snap.Items))
	for i, it := range snap.Items {
		items = append(items, InboxItemView{
			ID:           it.ID,
			OperationKey: it.Idempotency,
			Intent:       string(it.Intent),
			State:        string(it.State),
			Preview:      it.Preview,
			ByteSize:     it.ByteSize,
			Source:       it.Source,
			BlockReason:  it.BlockReason,
			CreatedAt:    it.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Position:     i + 1,
		})
	}
	return InboxSnapshotView{
		Revision:    snap.Revision,
		Paused:      snap.Paused,
		Recovered:   snap.Recovered,
		RecoveredN:  snap.RecoveredN,
		SessionPath: snap.SessionPath,
		Items:       items,
		ItemsCount:  len(items),
		Bytes:       snap.Capacity.Bytes,
		MaxItems:    snap.Capacity.MaxItems,
		MaxBytes:    snap.Capacity.MaxBytes,
	}
}

// RemoteInboxSnapshot reads the serve inbox for the tab's current route,
// fenced on generation/selection before and after the read.
func RemoteInboxSnapshot(ctx context.Context, r *Registry, tabID string) (InboxSnapshotView, error) {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Client == nil || tab.State != "ready" || tab.Routing.CurrentPath == "" || tab.Routing.RehydratingPath != "" {
		r.Mu.Unlock()
		return InboxSnapshotView{}, fmt.Errorf("remote tab %q is not ready for inbox reads", tabID)
	}
	client, base, path := tab.Client, tab.Base, tab.Routing.CurrentPath
	gen, selection := tab.Gen, tab.SelectionRevision
	r.Mu.Unlock()

	data, err := ServeGet(ctx, client, ServeURL(base, "/inbox?session="+url.QueryEscape(path)))
	if err != nil {
		return InboxSnapshotView{}, err
	}
	var snap sessioninbox.InboxSnapshot
	if err = json.Unmarshal(data, &snap); err != nil {
		return InboxSnapshotView{}, err
	}
	if snap.SessionPath == "" || agent.CanonicalSessionPath(snap.SessionPath) != agent.CanonicalSessionPath(path) {
		return InboxSnapshotView{}, fmt.Errorf("remote inbox session changed")
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.Tabs[tabID]
	if current != tab || current.Gen != gen || current.SelectionRevision != selection || current.Client != client || current.Base != base || current.State != "ready" || current.Routing.CurrentPath != path || current.Routing.RehydratingPath != "" {
		return InboxSnapshotView{}, fmt.Errorf("remote inbox route changed during read")
	}
	return SnapshotInboxView(snap), nil
}

// EnqueueFollowupAt preserves the route, rich input and caller's stable key.
// An uncertain POST is reconciled by reading its receipt, never replayed.
// invocationsJSON is the pre-marshaled InvocationRequest array (App 壳组包，
// 避免 main wire 类型入参).
func EnqueueFollowupAt(ctx context.Context, client *http.Client, base, path, display, submit string, invocationsJSON json.RawMessage, idempotency string) (InboxReceiptView, error) {
	body, err := json.Marshal(map[string]any{"intent": "followup", "input": submit, "display": display, "invocations": json.RawMessage(invocationsJSON), "idempotencyKey": idempotency})
	if err != nil {
		return InboxReceiptView{}, err
	}
	resp, err := ServeDoForSession(ctx, client, http.MethodPost, ServeURL(base, "/inbox/items"), body, path)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var receipt InboxReceiptView
			err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&receipt)
			if err == nil && receipt.ItemID != "" {
				return receipt, nil
			}
		} else {
			err = fmt.Errorf("follow-up enqueue failed (%d)", resp.StatusCode)
			if resp.StatusCode >= 400 && resp.StatusCode < 500 {
				if resp.StatusCode != http.StatusRequestTimeout {
					return InboxReceiptView{}, fmt.Errorf("%w: %v", ErrFollowupNotSubmitted, err)
				}
				return InboxReceiptView{}, err
			}
		}
	}
	if idempotency != "" {
		data, lookupErr := ServeGet(ctx, client, ServeURL(base, "/inbox/receipt?key="+url.QueryEscape(idempotency)+"&session="+url.QueryEscape(path)))
		var receipt InboxReceiptView
		if lookupErr == nil && json.Unmarshal(data, &receipt) == nil && receipt.ItemID != "" {
			return receipt, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("follow-up receipt unavailable")
	}
	return InboxReceiptView{}, err
}
