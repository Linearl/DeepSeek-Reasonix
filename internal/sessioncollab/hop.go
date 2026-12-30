package sessioncollab

import (
	"errors"
	"math"
	"strconv"
)

// Bounded mailboxes (including Bus MCP) keep the task-204 limits.
const (
	MinHop        = 3
	MaxHop        = 5
	MaxHopCeiling = 1000
)

// ClampHopLimit normalizes a configured ceiling. Unset (<= 0) keeps the default,
// and out-of-range values are clamped instead of rejected so callers that read a
// hand-edited config still get a usable chain limit.
func ClampHopLimit(limit int) int {
	if limit <= 0 {
		return MaxHop
	}
	if limit < MinHop {
		return MinHop
	}
	if limit > MaxHopCeiling {
		return MaxHopCeiling
	}
	return limit
}

var ErrInvalidHop = errors.New("invalid hop: expected a non-negative integer with room for the next hop")

// ValidHop checks representability of hop and hop+1, independent of policy.
func ValidHop(hop int) bool { return hop >= 0 && hop < math.MaxInt }

// ReplyHopHint is shared by the push and pull renderers. Never suggest
// an unrepresentable reply value, even for malformed historical mail.
func ReplyHopHint(hop int) string {
	if !ValidHop(hop) || !ValidHop(hop+1) {
		return "，请省略 hop"
	}
	return "，hop 传 " + strconv.Itoa(hop+1)
}

// ErrHopLimit reports a chain that reached its ceiling. The ceiling itself is
// appended by the caller, so the message always names the value in force.
var ErrHopLimit = errors.New("talk_to_session: hop limit exceeded")
