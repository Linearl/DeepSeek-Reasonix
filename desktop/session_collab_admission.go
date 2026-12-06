package main

import (
	"log/slog"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// collabAdmissionStalePendingThreshold（sweep 唯一消费，随 sweep 留根）。
const collabAdmissionStalePendingThreshold = 30 * time.Minute

// sweepStaleMailPending is the pump-side retention sweep (tl1340 ④). "已读
// 未消费" at the mail layer means: the pump's Claim re-reads the message every
// pass (at-least-once delivery contract) while nothing settles it — after the
// threshold it is stranded. One WARN per message per threshold window keeps it
// visible without flooding the log at the 4s tick; entries for messages that
// left the mailbox are dropped so the dedup map cannot grow without bound.
func (p *sessionCollabPump) sweepStaleMailPending(now time.Time) {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	mail := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	contacts := mail.PendingContacts()
	if len(contacts) == 0 {
		p.staleWarnedMu.Lock()
		p.staleWarned = nil
		p.staleWarnedMu.Unlock()
		return
	}
	roster := p.app.collabRosterIndex()
	stillPending := make(map[string]bool)
	type staleHit struct {
		contact string
		msg     sessioncollab.MailMessage
	}
	var hits []staleHit
	for _, contact := range contacts {
		pending, err := mail.Peek(contact)
		if err != nil {
			continue
		}
		for _, msg := range pending {
			stillPending[msg.ID] = true
			sent := time.UnixMilli(msg.At)
			if now.Sub(sent) < collabAdmissionStalePendingThreshold {
				continue
			}
			p.staleWarnedMu.Lock()
			last, warned := p.staleWarned[msg.ID]
			suppress := warned && now.Sub(last) < collabAdmissionStalePendingThreshold
			if !suppress {
				if p.staleWarned == nil {
					p.staleWarned = map[string]time.Time{}
				}
				p.staleWarned[msg.ID] = now
			}
			p.staleWarnedMu.Unlock()
			if !suppress {
				hits = append(hits, staleHit{contact: contact, msg: msg})
			}
		}
	}
	for _, h := range hits {
		topic := ""
		if id, ok := roster[h.contact]; ok {
			topic = id.TopicID
		}
		age := now.Sub(time.UnixMilli(h.msg.At))
		logDeliveryDecision(slog.LevelWarn, "stale",
			"mail_pending_over_threshold", h.contact, topic,
			"msg_id", h.msg.ID,
			"from", h.msg.From,
			"age_minutes", int(age.Minutes()))
	}
	// The threshold-window dedup means a stranded message re-warns at most
	// once per window — searchable without being a 4s-tick flood.
	p.staleWarnedMu.Lock()
	for id := range p.staleWarned {
		if !stillPending[id] {
			delete(p.staleWarned, id)
		}
	}
	p.staleWarnedMu.Unlock()
}
