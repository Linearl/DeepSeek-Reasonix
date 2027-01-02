package main

import (
	"strings"
	"sync"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// Task 225: contact-bound task-source grants. A dispatch from sourceContact
// hands targetContact work, so target's approval prompts may cascade to
// source's Ask channel while the grant is fresh. The registry is process-local
// by design: a restart ends the dispatched task's authorization window, and
// the fallback is the pre-225 local prompt — the safe side.

type cascadeGrant struct {
	source     string
	messageID  string
	grantedAt  time.Time
	generation uint64
}

const cascadeGrantTTL = 24 * time.Hour

var (
	cascadeGrantsMu        sync.Mutex
	cascadeGrants          = map[string]cascadeGrant{}
	cascadeGrantGeneration uint64
)

// cascadeApp is set at desktop startup; one App per process.
var cascadeApp *App

func registerCascadeGrant(target, source, messageID string) {
	target = strings.TrimSpace(target)
	source = strings.TrimSpace(source)
	if target == "" || source == "" || target == source || strings.TrimSpace(messageID) == "" {
		return
	}
	cascadeGrantsMu.Lock()
	cascadeGrantGeneration++
	cascadeGrants[target] = cascadeGrant{source: source, messageID: messageID, grantedAt: time.Now(), generation: cascadeGrantGeneration}
	cascadeGrantsMu.Unlock()
}

// cascadeDelegateFor resolves the Ask channel of the task source for the
// session at selfPath (task 225). Any miss — no grant, an expired grant, the
// source runtime gone — returns ok=false and the caller keeps the prompt
// local: the exact pre-225 behavior. The source controller itself is the
// delegate: its own semantics decide (autopilot answers; otherwise its user
// is asked), which is the ruling's "delegate per the parent's policy".
func cascadeDelegateFor(selfPath string) (agent.Asker, string, bool) {
	if cascadeApp == nil {
		return nil, "", false
	}
	contact := strings.TrimSpace(agent.SessionContactID(selfPath))
	if contact == "" {
		return nil, "", false
	}
	cascadeGrantsMu.Lock()
	grant, has := cascadeGrants[contact]
	cascadeGrantsMu.Unlock()
	if !has || time.Since(grant.grantedAt) >= cascadeGrantTTL {
		return nil, "", false
	}
	for _, t := range cascadeApp.sessionCollabLiveTargets(nil) {
		if t.contactID != grant.source || t.ctrl == nil {
			continue
		}
		if ctrl, ok := t.ctrl.(*control.Controller); ok && ctrl != nil {
			return control.CascadeGrant{Controller: ctrl, MessageID: grant.messageID, Generation: grant.generation}, grant.source, true
		}
	}
	return nil, "", false
}

// cascadeSourceCapabilityFor (task 1022) reports what the desktop knows about
// a task source's ability to answer a forwarded ask — the tl 994 routeAsk
// screen's capability input. Reachable only when cascadeDelegateFor already
// found a live runtime with that contact, so Liveness is true here; nil or an
// undeclared capability keeps the control layer fail-closed local.
// tl2681 (tl2678 D2): LiveResponder reads the focused tab — the one mounted,
// watched answer surface. Background tabs park the card unseen and detached
// runtimes have no tab; both report false, so the approval lane keeps the
// prompt local (the ask lane ignores the field, per its own tl2602 screen).
func cascadeSourceCapabilityFor(source string) *control.CascadeSource {
	if cascadeApp == nil {
		return nil
	}
	contact := strings.TrimSpace(source)
	if contact == "" {
		return nil
	}
	for _, t := range cascadeApp.sessionCollabLiveTargets(nil) {
		if t.contactID != contact || t.ctrl == nil {
			continue
		}
		return &control.CascadeSource{
			Contact:       contact,
			Heartbeat:     cascadeApp.isHeartbeatTopicSession(t.topicID),
			AskResponder:  true,
			LatencyBudget: 0, // no declared latency yet; routeAsk keeps the configured wait
			Liveness:      true,
			LiveResponder: t.activeTab, // tl2681: focused tab = a mounted, watched answer surface
		}
	}
	return nil
}
