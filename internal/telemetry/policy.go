// Package telemetry collects and uploads bounded, content-free CLI counters.
package telemetry

import (
	"os"
	"regexp"
	"strings"
)

var releaseVersionPattern = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+][0-9A-Za-z._-]+)?$`)

// Enabled applies the fail-closed CLI telemetry policy. Explicit "on" permits
// local headless runs, but never overrides CI, development builds, or
// environment opt-outs.
func Enabled(mode, version string, interactive bool) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "off" || !releaseVersionPattern.MatchString(strings.TrimSpace(version)) {
		return false
	}
	if envOptOut() || inCI() {
		return false
	}
	if mode == "on" {
		return true
	}
	return interactive
}

func envOptOut() bool {
	if strings.TrimSpace(os.Getenv("DO_NOT_TRACK")) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("REASONIX_TELEMETRY"))) {
	case "0", "false", "off", "no":
		return true
	default:
		return false
	}
}

func inCI() bool {
	for _, key := range []string{
		"CI", "CONTINUOUS_INTEGRATION", "GITHUB_ACTIONS", "GITLAB_CI",
		"BUILDKITE", "CIRCLECI", "JENKINS_URL", "TEAMCITY_VERSION", "TF_BUILD",
	} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

// Exported wrappers for the desktop beacon (tl1998): the desktop surface
// applies the same fail-closed channels as the CLI so opt-out semantics stay
// identical across surfaces (single source of truth — the channel checks must
// not drift into two implementations).

// EnvOptOut reports whether DO_NOT_TRACK or REASONIX_TELEMETRY asks for no
// reporting.
func EnvOptOut() bool { return envOptOut() }

// InCI reports whether the process looks like a CI runner.
func InCI() bool { return inCI() }

// IsReleaseVersion reports whether the version string matches the release
// format. Development builds (un-injected "dev", 0.0.0-dev, …) never report.
func IsReleaseVersion(v string) bool {
	return releaseVersionPattern.MatchString(strings.TrimSpace(v))
}
