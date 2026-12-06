package desktopremote

import "context"

// Kernel is the desktop shell's view of the remote subsystem: one interface
// over the SSH hosts/serves/forwards/filetools surface, expressed purely in
// package view types. The concrete manager satisfies it from package main
// until the manager family lands here (tl2012 later segments, together with
// its cred-proxy/model/tab interlock partners); tests inject fakes through
// the main-side remoteKernel alias.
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

	ListDir(ctx context.Context, hostID, path string) ([]RemoteDirEntry, error)
	ReadFile(ctx context.Context, hostID, path string) (RemoteFilePreview, error)
	WriteFile(ctx context.Context, hostID, path, body string, expectMtime int64) (RemoteWriteResult, error)
	Mkdir(ctx context.Context, hostID, path string) error
	Rename(ctx context.Context, hostID, oldPath, newPath string) error
	Delete(ctx context.Context, hostID, path string, recursive bool) error

	Forwards(hostID string) []RemoteForwardView
	AddForward(hostID string, in RemoteForwardInput) (RemoteForwardView, error)
	RemoveForward(hostID, forwardID string) error

	EnsureServer(ctx context.Context, hostID, workspace string) (RemoteServerView, string, error)
	SwitchCredentialProxyModel(ctx context.Context, hostID, workspace, currentRef, nextRef, expectedPath string) error
	StopServer(hostID, workspace string) error
	ServerStatus(hostID, workspace string) RemoteServerView
	// ServeSnapshot is the read-only lookup for already-running serves; it
	// must never contact the remote or wake anything up.
	ServeSnapshot(hostID, workspace string) (RemoteServerView, string, bool)
	ServerLogs(ctx context.Context, hostID, workspace string, tailLines int) (string, error)
	CheckPlatform(ctx context.Context, hostID string) error
	Close() error
}
