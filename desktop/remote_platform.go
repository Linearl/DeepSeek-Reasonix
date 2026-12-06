package main

import (
	"context"
	"fmt"
	"strings"

	"reasonix/internal/remote/bootstrap"
)



// CheckPlatform applies the same ParseUname gate EnsureServe uses immediately
// after connection instead of failing later during serve bootstrap.
func (m *desktopRemoteManager) CheckPlatform(ctx context.Context, hostID string) error {
	mh := m.managed(hostID)
	if mh == nil || mh.client == nil {
		return fmt.Errorf("host %q is not connected", hostID)
	}
	opCtx, cancel := managedOperationContext(ctx, mh)
	defer cancel()
	res, err := mh.client.Exec(opCtx, "uname -sm")
	if err != nil || strings.TrimSpace(string(res.Stdout)) == "" {
		return fmt.Errorf("remote host platform check failed: cannot detect OS (supported: Linux, macOS)")
	}
	if _, _, parseErr := bootstrap.ParseUname(string(res.Stdout)); parseErr != nil {
		return fmt.Errorf("remote host platform check failed: %w", parseErr)
	}
	return nil
}
