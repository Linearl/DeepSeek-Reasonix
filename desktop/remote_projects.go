package main

import (
	"fmt"
	"sync/atomic"
	"time"

)

// remoteTabModelSeq stamps every remote-tab model assignment; the credential
// proxy uses the stamps to resolve "most recently set" without relying on map
// iteration order.
var remoteTabModelSeq atomic.Uint64

// ── View structs mirrored in frontend/src/lib/types.ts ──

type RemoteProjectView struct {
	HostID    string `json:"hostId"`
	Workspace string `json:"workspace"`
	Title     string `json:"title,omitempty"`
	Color     string `json:"color,omitempty"`
	// Merged marks that an overlapping pin already existed and the returned
	// Workspace is that existing group's canonical path — no new pin was added.
	Merged bool `json:"merged,omitempty"`
}

// RemoteTabOpenOptions mirrors the frontend opts bag: NewSession lands the
// tab in a fresh serve session; SessionName resumes a listed one.
type RemoteTabOpenOptions struct {
	NewSession   bool   `json:"newSession,omitempty"`
	SessionName  string `json:"sessionName,omitempty"`
	SessionPath  string `json:"sessionPath,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
}

// ── Remote project tabs ──









// removeRemoteTabOrderID drops one id from the remote strip order.
func removeRemoteTabOrderID(order []string, id string) []string {
	out := order[:0]
	for _, existing := range order {
		if existing != id {
			out = append(out, existing)
		}
	}
	return out
}









// waitForRemoteHost polls the kernel until the host is usable. The frontend
// has waitForRemoteConnection over status events; this is the same contract
// server-side for cold OpenRemoteProjectTab calls.
func waitForRemoteHost(rt remoteKernel, hostID string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		for _, s := range rt.Statuses() {
			if s.HostID != hostID {
				continue
			}
			switch s.State {
			case "connected", "degraded":
				return nil
			case "stopped":
				if s.Error != "" {
					return fmt.Errorf("remote host %q: %s", hostID, s.Error)
				}
				return fmt.Errorf("remote host %q stopped", hostID)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("remote host %q: connection timed out", hostID)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
