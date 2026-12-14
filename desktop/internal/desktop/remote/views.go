package desktopremote

// views.go — tl2070 波2：remote kernel 视图 DTO 13 类+EventSink/Kernel 接缝
// 自 main（remote_app.go）迁入。①a 漂移第二批：绑定签名视图类型随域
// 漂移（main 留别名，models.ts 命名空间登记见 check-bridge-signatures）。

import (
	"context"
)

type EventSink interface {
	// OnStatus/OnForwards/OnServer receive kernel Status transitions for
	// bridging to the frontend. All methods may be called from kernel
	// goroutines.（导出面：main App 实现跨包接口）
	OnStatus(RemoteConnectionStatusView)
	OnForwards(hostID string, forwards []RemoteForwardView)
	OnServer(RemoteServerView)
}

// ── App wiring ──

// ── View structs mirrored in frontend/src/lib/types.ts ──

type RemoteHostView struct {
	ID               string `json:"id"`
	Label            string `json:"label"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	User             string `json:"user"`
	IdentityFile     string `json:"identityFile"`
	ProxyJump        string `json:"proxyJump"`
	DefaultWorkspace string `json:"defaultWorkspace"`
	ServeInstall     string `json:"serveInstall"`
	CredentialMode   string `json:"credentialMode"`
	UseSSHConfig     bool   `json:"useSSHConfig"`
	PasswordSet      bool   `json:"passwordSet,omitempty"`
	KeyPassphraseSet bool   `json:"keyPassphraseSet,omitempty"`
}

type RemoteHostInput struct {
	Label                    string `json:"label"`
	Host                     string `json:"host"`
	Port                     int    `json:"port"`
	User                     string `json:"user"`
	IdentityFile             string `json:"identityFile"`
	ProxyJump                string `json:"proxyJump"`
	DefaultWorkspace         string `json:"defaultWorkspace"`
	ServeInstall             string `json:"serveInstall"`
	CredentialMode           string `json:"credentialMode"`
	UseSSHConfig             bool   `json:"useSSHConfig"`
	Password                 string `json:"password,omitempty"`
	KeyPassphrase            string `json:"keyPassphrase,omitempty"`
	ClearPassword            bool   `json:"clearPassword,omitempty"`
	ClearPassphrase          bool   `json:"clearPassphrase,omitempty"`
	PreserveExistingSettings bool   `json:"preserveExistingSettings,omitempty"`
}

type RemoteFingerprintView struct {
	HostID  string `json:"hostId"`
	Address string `json:"address"`
	KeyType string `json:"keyType"`
	SHA256  string `json:"sha256"`
}

type RemoteConnectionStatusView struct {
	HostID       string                            `json:"hostId"`
	State        string                            `json:"state"`
	Error        string                            `json:"error,omitempty"`
	ErrorDetails *RemoteConnectionErrorDetailsView `json:"errorDetails,omitempty"`
	Fingerprint  *RemoteFingerprintView            `json:"fingerprint,omitempty"`
	SecretPrompt *RemoteSecretPromptView           `json:"secretPrompt,omitempty"`
	Attempt      int                               `json:"attempt,omitempty"`
}

// RemoteSecretPromptView contains prompt metadata only. Secret text travels
// one way through ConfirmRemoteSecret and is never emitted in Status events.
type RemoteSecretPromptView struct {
	PromptID string `json:"promptId"`
	HostID   string `json:"hostId"`
	Host     string `json:"host"`
	Kind     string `json:"kind"` // password | passphrase
	Identity string `json:"identity,omitempty"`
}

type RemoteKnownHostLocationView struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

type RemoteConnectionErrorDetailsView struct {
	Code             string                        `json:"code"`
	PresentedSHA256  string                        `json:"presentedSha256,omitempty"`
	KnownHostRecords []RemoteKnownHostLocationView `json:"knownHostRecords,omitempty"`
}

type RemoteDirEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	IsDir     bool   `json:"isDir"`
	Size      int64  `json:"size"`
	MtimeUnix int64  `json:"mtimeUnix"`
	Symlink   bool   `json:"symlink"`
}

// RemoteDirPageView is one page of a paged directory listing (tl2188r5 S1
// 策略面). Done=true means the listing is complete — no further pages exist
// and the frontend must not render a 加载更多 affordance for the dir.
type RemoteDirPageView struct {
	Entries []RemoteDirEntry `json:"entries"`
	Done    bool             `json:"done"`
}

type RemoteFilePreview struct {
	Path      string `json:"path"`
	Body      string `json:"body"`
	Size      int64  `json:"size"`
	MtimeUnix int64  `json:"mtimeUnix"`
	Truncated bool   `json:"truncated"`
	Binary    bool   `json:"binary"`
	Err       string `json:"err,omitempty"`
	// tl2167 explorer media preview: set when the extension allow-list and
	// magic-byte gate both pass and the file fits the byte cap. MediaBytes
	// are short-lived pool bytes; the binding layer hands the frontend a
	// tokenized URL instead of raw bytes. MediaTooLarge reports the cap
	// rejection so the UI can offer the download path instead of silence.
	Kind          string `json:"kind,omitempty"`
	Mime          string `json:"mime,omitempty"`
	URL           string `json:"url,omitempty"`
	MediaTooLarge bool   `json:"mediaTooLarge,omitempty"`
	MediaBytes    []byte `json:"-"`
}

// RemoteFileInfoView is the "file properties" payload for the remote explorer
// right-click menu (tl2167): size, permission bits, and modification time.
type RemoteFileInfoView struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MtimeUnix int64  `json:"mtimeUnix"`
	// ModeString renders the Go FileMode bits filled from the SFTP stat
	// (e.g. "-rwxr-xr-x"); empty when the stat did not resolve.
	ModeString string `json:"modeString,omitempty"`
	IsDir      bool   `json:"isDir"`
	Symlink    bool   `json:"symlink"`
	Err        string `json:"err,omitempty"`
}

type RemoteWriteResult struct {
	OK           bool  `json:"ok"`
	Conflict     bool  `json:"conflict"`
	NewMtimeUnix int64 `json:"newMtimeUnix"`
}

type RemoteForwardInput struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Label      string `json:"label"`
}

type RemoteForwardView struct {
	ID         string `json:"id"`
	HostID     string `json:"hostId"`
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Label      string `json:"label"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
}

type RemoteServerView struct {
	HostID     string `json:"hostId"`
	Workspace  string `json:"workspace"`
	State      string `json:"state"`
	Message    string `json:"message,omitempty"`
	LocalURL   string `json:"localUrl,omitempty"`
	InstanceID string `json:"instanceId,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ── Kernel seam ──

// Kernel is the desktop's View of the remote subsystem. The concrete
// *Manager satisfies it; remote_app_test.go injects a fake.
type Kernel interface {
	Hosts() ([]RemoteHostView, error)
	AddHost(RemoteHostInput) (RemoteHostView, error)
	UpdateHost(id string, in RemoteHostInput) (RemoteHostView, error)
	RemoveHost(id string) error
	ScanSSHConfig() ([]RemoteHostInput, error)

	Connect(hostID string) error
	Disconnect(hostID string) error
	Statuses() []RemoteConnectionStatusView
	ResolveHostKey(hostID string, accept bool) error
	ResolveSecret(hostID, promptID, secret string, accept bool) error

	ListDir(Ctx context.Context, hostID, path string) ([]RemoteDirEntry, error)
	// ListDirPage delivers one page of a paged listing (tl2188r5 S1 策略面):
	// caller-paced remoteListPageSize-entry chunks instead of one unbounded
	// ReadDir — the UGREEN NAS kills the session 0.2-0.3s into a sustained
	// READDIR burst on a 74K directory (双路取证定谳 20261214). CloseDirListing
	// retires the per-dir server handle when the frontend collapses the dir
	// or navigates away.
	ListDirPage(Ctx context.Context, hostID, path string) (RemoteDirPageView, error)
	CloseDirListing(hostID, path string)
	ReadFile(Ctx context.Context, hostID, path string) (RemoteFilePreview, error)
	WriteFile(Ctx context.Context, hostID, path, body string, expectMtime int64) (RemoteWriteResult, error)
	Mkdir(Ctx context.Context, hostID, path string) error
	Rename(Ctx context.Context, hostID, oldPath, newPath string) error
	Delete(Ctx context.Context, hostID, path string, recursive bool) error
	// StatPath/Download back the explorer right-click menu (tl2167): file
	// properties (size/permission/mtime) and download-to-local streaming.
	StatPath(Ctx context.Context, hostID, path string) (RemoteFileInfoView, error)
	Download(Ctx context.Context, hostID, path, localPath string) error

	Forwards(hostID string) []RemoteForwardView
	AddForward(hostID string, in RemoteForwardInput) (RemoteForwardView, error)
	RemoveForward(hostID, forwardID string) error

	EnsureServer(Ctx context.Context, hostID, workspace string) (RemoteServerView, string, error)
	SwitchCredentialProxyModel(Ctx context.Context, hostID, workspace, currentRef, nextRef, expectedPath string) error
	StopServer(hostID, workspace string) error
	ServerStatus(hostID, workspace string) RemoteServerView
	// ServeSnapshot is the read-only lookup for already-running Serves; it
	// must never contact the remote or wake anything up.
	ServeSnapshot(hostID, workspace string) (RemoteServerView, string, bool)
	ServerLogs(Ctx context.Context, hostID, workspace string, tailLines int) (string, error)
	CheckPlatform(Ctx context.Context, hostID string) error
	Close() error
}

// ── App wiring ──












// ── Bound methods ──












