package main

import (
	"errors"
	"log/slog"
	"sync/atomic"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// One synchronous pump pass owns these values. Never attach a pass to App,
// a controller or an asynchronous wake. All former config.Load calls used
// the process root ".", including delivery to tabs in other workspaces.
type collabConfigPass struct {
	syncMerge   bool
	revision    config.CollabRevision
	settings    *collabPassSettings
	probeFailed bool
}

type collabPassSettings struct {
	gate, detached, idempotent bool
	allow, deny                []string
}

var (
	collabLoadForRoot       = config.LoadForSessionCollab
	collabRevisionFailures  atomic.Uint64
	errCollabConfigChanging = errors.New("session-collab: config changed during both reads; leaving mail pending")
)

func (p *collabConfigPass) probe(root string) (version config.CollabRevision, ok bool) {
	if p.probeFailed {
		return version, false
	}
	defer func() {
		panicked := recover() != nil
		if panicked || !ok {
			// Disable only the optimization for the rest of this pass.
			p.probeFailed = true
			slog.Warn("session-collab: revision unavailable, loading settings directly", "panic", panicked, "count", collabRevisionFailures.Add(1))
			ok = false
		}
	}()
	return config.SessionCollabRevision(root)
}

// A failed probe disables all revision work, including the consumed digest.
func (p *collabConfigPass) direct(root string) *collabPassSettings {
	cfg, err := configLoadForRoot(root)
	if err != nil {
		cfg = nil
	}
	return p.settingsFrom(cfg)
}

// A nil result is reserved for consecutive edits during both load attempts.
// A real load error still yields the legacy defaults, never the old policy.
func (p *collabConfigPass) current(root string) *collabPassSettings {
	before, ok := p.probe(root)
	if ok && p.settings != nil && before == p.revision {
		return p.settings
	}
	p.settings = nil
	if !ok {
		return p.direct(root)
	}
	for attempt := 0; attempt < 2; attempt++ {
		cfg, consumed, err := collabLoadForRoot(root)
		if err != nil || cfg == nil {
			return p.settingsFrom(nil)
		}
		after, valid := p.probe(root)
		if !valid {
			// The probe failed after parsing. Use a fresh, uncached read.
			return p.direct(root)
		}
		// Matching probes alone miss A -> B -> A during the actual merge.
		if before != after || (consumed != nil && *consumed != after.Sources) {
			// Retry once without applying the superseded policy or merge mode.
			before = after
			continue
		}
		settings := p.settingsFrom(cfg)
		if consumed != nil && !cfg.HasLoadWarnings() {
			p.revision, p.settings = after, settings
		}
		return settings
	}
	return nil
}

func (p *collabConfigPass) settingsFrom(cfg *config.Config) *collabPassSettings {
	// All four readers have the original nil behavior: gate off, empty
	// lists, foreground, dedup on. A failed load leaves merge unchanged.
	if p.syncMerge {
		syncCollabInboxMergeMode(cfg)
	}
	settings := &collabPassSettings{
		gate:       session.CollabAdmissionGateFromConfig(cfg),
		detached:   session.CollabOpenDetachedFromConfig(cfg),
		idempotent: config.SessionCollabMailIdempotentEnabled(cfg),
	}
	if settings.gate {
		settings.allow, settings.deny = session.CollabAdmissionListsFromConfig(cfg)
	}
	return settings
}

// The identity roster is scoped to a target, like the original pump.
// The admission lists, gate, observability and dedup settings change together.
type collabTargetPolicy struct {
	pass        *collabConfigPass
	rosterIndex func() map[string]sessioncollab.Identity
	roster      map[string]sessioncollab.Identity
	settings    *collabPassSettings
}

func (p *collabTargetPolicy) refresh(d *collabDelivery) (bool, error) {
	next := p.pass.current(".")
	if next != nil && next.gate && p.roster == nil {
		p.roster = p.rosterIndex()
		next = p.pass.current(".")
	}
	if next == nil {
		return false, errCollabConfigChanging
	}
	if p.settings == next {
		return false, nil
	}
	p.settings = next
	d.Observ = next.gate
	d.Admit = nil
	if next.gate {
		d.Admit = func(msg sessioncollab.MailMessage) sessioncollab.AdmissionDecision {
			return resolveCollabAdmissionDecision(msg, p.roster, next.allow, next.deny)
		}
	}
	return true, nil
}
