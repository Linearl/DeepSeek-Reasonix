package devnotify

import (
	"fmt"
	"strings"
	"time"
)

// Allowed notification action keys (closed allowlist per tl2116 spec).
const (
	ActionOpenURL     = "open_url"
	ActionOpenWebview = "open_webview"
	ActionSetSetting  = "set_setting"
)

// NotificationAction represents the accept button action on a developer notification.
type NotificationAction struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Notification aligns with NAS rev6 GET /t/notifications (zhihu++ OnlineHomeNotification shape).
type Notification struct {
	UUID      string              `json:"uuid"`
	ExpiresAt string              `json:"expiresAt,omitempty"`
	Title     string              `json:"title"`
	Content   string              `json:"content"`
	Accept    *NotificationAction `json:"accept,omitempty"`
	Dismiss   string              `json:"dismiss,omitempty"`
}

// PollOption represents a single option within a developer poll.
type PollOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Votes int    `json:"votes,omitempty"`
}

// Poll aligns with NAS rev6 GET /t/polls.
type Poll struct {
	ID          string       `json:"id"`
	Title       string       `json:"title"`
	Description string       `json:"description,omitempty"`
	ExpiresAt   string       `json:"expiresAt,omitempty"`
	Options     []PollOption `json:"options"`
	MyVote      string       `json:"myVote,omitempty"`
}

// VotePayload is sent to POST /t/polls/vote (NAS rev8 accepts public_ip).
type VotePayload struct {
	PollID    string `json:"poll_id"`
	OptionID  string `json:"option_id"`
	InstallID string `json:"install_id"`
	PublicIP  string `json:"public_ip,omitempty"`
}

// Snapshot is the read-only view exposed to the desktop frontend.
type Snapshot struct {
	Enabled       bool              `json:"enabled"`
	Notifications []Notification    `json:"notifications"`
	Polls         []Poll            `json:"polls"`
	PendingVotes  map[string]string `json:"pendingVotes"`
	LastFetchedAt string            `json:"lastFetchedAt,omitempty"`
}

// ValidateAction enforces the closed allowlist of supported notification actions.
func ValidateAction(a *NotificationAction) error {
	if a == nil {
		return nil
	}
	key := strings.TrimSpace(a.Key)
	val := strings.TrimSpace(a.Value)
	if val == "" {
		return fmt.Errorf("devnotify: action %q requires non-empty value", key)
	}
	switch key {
	case ActionOpenURL, ActionOpenWebview:
		lower := strings.ToLower(val)
		if !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "http://") {
			return fmt.Errorf("devnotify: %s requires http(s) url", key)
		}
		return nil
	case ActionSetSetting:
		if !strings.Contains(val, "=") {
			return fmt.Errorf("devnotify: set_setting requires key=value format")
		}
		return nil
	default:
		return fmt.Errorf("devnotify: unsupported action key %q", key)
	}
}

// IsExpired reports whether expiresAt is a parseable past timestamp relative to now.
// Empty or unparseable expiresAt is treated as non-expiring.
func IsExpired(expiresAt string, now time.Time) bool {
	s := strings.TrimSpace(expiresAt)
	if s == "" {
		return false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return !now.Before(t)
	}
	if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
		return !now.Before(t)
	}
	return false
}
