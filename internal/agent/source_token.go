package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/evidence"
	"reasonix/internal/tool"
)

func sourceTokenArgs(arguments string) (token string, lineRange bool) {
	var p struct {
		SourceToken string `json:"source_token"`
		LineRange   any    `json:"line_range"`
	}
	if json.Unmarshal([]byte(arguments), &p) != nil {
		return "", false
	}
	span, _ := p.LineRange.(string)
	return strings.TrimSpace(p.SourceToken), span != ""
}

// A citation must itself be eligible and current before other windows may
// complete its coverage. Neither a fresh read nor a write restoring identical
// bytes can revive an expired token.
func validateSourceToken(observations []evidence.TextObservation, info tool.EvidenceTargetInfo, token string) (reason, recovery string) {
	found := false
	for _, o := range observations {
		if o.Token != token {
			continue
		}
		found = true
		if info.Snapshot != "" && o.Snapshot != "" && o.Snapshot != info.Snapshot {
			return "stale_or_partial_evidence", fmt.Sprintf("%s changed since source_token %q was issued. Re-read it and cite the new source_token", info.Path, token)
		}
	}
	if !found {
		return "source_token_unknown", fmt.Sprintf("source_token %q does not name a read of %s eligible after the last write in this turn. Re-read the file and cite the [source_token ...] line printed at the end of that read_file result", token, info.Path)
	}
	return "", ""
}
