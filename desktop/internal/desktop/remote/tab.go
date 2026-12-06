package desktopremote

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/event"
)

// Tab is one open remote project tab (tl2012: migrated from main as remoteTab;
// main keeps the remoteTab alias until G-batch shell collapse). Field
// visibility follows the tabcore.WorkspaceTab precedent: exported fields, lock
// discipline comments moved with the fields.

// Tab is one open remote project tab.
type Tab struct {
	SelectionMu sync.Mutex // orders resume outcomes and queued registrations
	SessionMu   sync.Mutex
	// routeEventMu orders foreground-route adoption with route-scoped frames.
	// It stays separate from remoteTabMu so frontend callbacks run unlocked;
	// lock order is routeEventMu, then App.remoteTabMu.
	RouteEventMu sync.Mutex
	Id           string
	Ref          tabcore.RemoteTabRef
	State        string
	Err          string
	Session      TabSessionState
	HostLabel    string
	// topicTitle starts as the workspace name and adopts the generated title.
	TopicTitle   string
	TitleRefresh TabTitleRefreshState
	// model is the desktop-owned current model ref for this remote tab.
	// modelSeq orders concurrent writes for deterministic proxy registration.
	Model    string
	ModelSeq uint64
	Settings TabModelApplicationState // guarded by remoteTabMu

	// Bridge fields are protected by App.remoteTabMu. gen fences old pumps;
	// client preserves cookies and token permits a new handshake.
	Client *http.Client
	Base   string
	Token  string
	Gen    uint64
	Cancel context.CancelFunc
	// attachedGen marks a pump that survived the open/session-entry barrier.
	// It stays internal so ListTabs never exposes a transient non-wire state.
	AttachedGen uint64
	// Pending approval/ask frames are retained while the frontend surface is
	// inactive. RemoteTabSnapshot replays them when that surface mounts again.
	PendingEvents map[string]json.RawMessage

	// Transient runtime state is projected into TabMeta even while this tab is
	// inactive, matching the local tab strip's running/prompt/job indicators.
	Runtime          TabRuntimeState
	RuntimeStates    map[string]event.RuntimeStateSnapshot
	RuntimeUnknown   map[string]uint64
	RuntimeConflicts map[string]event.RuntimeStateSnapshot
	// routing fences all-session SSE and retains background project-tree state.
	Routing TabSessionRouting
	// selectionRevision fences async OpenRemoteProjectTab resumes so an older
	// rejected request cannot restore metadata over a newer user selection.
	SelectionRevision uint64
	PendingSelection  *TabPendingOpenSelection
}

type TabRuntimeState struct {
	SyncFailed bool
	Snapshot   event.RuntimeStateSnapshot
	// revision orders asynchronous /status snapshots against newer requests
	// and SSE-derived runtime mutations within the same connection generation.
	Revision        uint64
	Running         bool
	TurnStartedAt   int64
	PendingPrompt   bool
	BackgroundJobs  int
	CancelRequested bool
	Cancellable     bool
}

type TabSessionState struct {
	NewSession bool
	Name       string
	Path       string
	Reset      bool
	// takenOver marks a session a local runtime on the serve host took over:
	// this tab is a read-only spectator until it reclaims the session.
	TakenOver bool
	// instanceID identifies the Serve process that owns this session. A
	// changed id requires explicit /new or /resume re-entry before ready.
	InstanceID string
}

type TabTitleRefreshState struct {
	Path string
	Seq  uint64
}

type TabOpenRegistration struct {
	ReuseID           string
	ReuseBlank        bool
	Revive            bool
	CommitSelection   bool
	Selection         *TabPendingOpenSelection
	PreviousSelection *TabOpenSelection
	Retired           []context.CancelFunc
}

type TabOpenSelection struct {
	Session     TabSessionState
	TopicTitle  string
	CurrentPath string
	Pending     map[string]json.RawMessage
	Runtime     TabRuntimeState
	Revision    uint64
}

type TabSessionRouting struct {
	CurrentPath       string
	RehydratingPath   string
	RehydratingFrames []json.RawMessage
	Running           map[string]bool
	Revision          uint64
	// pathRevision changes only when foreground identity changes. Unlike
	// revision, background running/listing refreshes do not advance it.
	PathRevision uint64
}

// TabPendingOpenSelection retains the newest session-selection intent
// while an existing shell is still attaching. The local identity must not
// advance until Serve can accept the matching /resume or /new request.
type TabPendingOpenSelection struct {
	Name              string
	Path              string
	Title             string
	NewSession        bool
	ReuseBlank        bool
	Revision          uint64
	Deferred          bool
	IdentityCommitted bool
	Previous          *TabOpenSelection
}

// TabModelApplicationState is scoped to one acknowledged session binding.
type TabModelApplicationState struct {
	Revision        string
	Failure         string
	FailureRevision string
	Generation      uint64
	SessionPath     string
	// unsupportedGen records a generation whose Serve predates model-settings;
	// a reconnect or replacement generation probes the protocol again.
	UnsupportedGen uint64
}
