package telemetry

import "testing"

// policy_tl1998_test.go pins the exported wrappers the desktop beacon reuses
// (tl1998): identical opt-out semantics on both surfaces, single source of
// truth — if the CLI channel checks drift, the desktop gate drifts with them
// and this test goes red.

func TestEnvOptOutWrapsCLISemantics(t *testing.T) {
	t.Setenv("DO_NOT_TRACK", "1")
	t.Setenv("REASONIX_TELEMETRY", "")
	if !EnvOptOut() {
		t.Fatal("DO_NOT_TRACK=1 must opt out through the exported wrapper")
	}
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("REASONIX_TELEMETRY", "OFF")
	if !EnvOptOut() {
		t.Fatal("REASONIX_TELEMETRY=off (case-insensitive) must opt out")
	}
	t.Setenv("REASONIX_TELEMETRY", "")
	if EnvOptOut() {
		t.Fatal("clear environment must not opt out")
	}
}

func TestInCIWrapsCLISemantics(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	if !InCI() {
		t.Fatal("GITHUB_ACTIONS must be detected as CI")
	}
	// inCI() 的指示变量全集（policy.go）：只清 GITHUB_ACTIONS 不够——在真实
	// CI runner 上 CI=true 等同族变量仍会点亮判定（2027-01-01 巡检实证）。
	for _, key := range []string{
		"CI", "CONTINUOUS_INTEGRATION", "GITHUB_ACTIONS", "GITLAB_CI",
		"BUILDKITE", "CIRCLECI", "JENKINS_URL", "TEAMCITY_VERSION", "TF_BUILD",
	} {
		t.Setenv(key, "")
	}
	if InCI() {
		t.Fatal("clear environment must not look like CI")
	}
}

func TestIsReleaseVersionMatchesCLIPattern(t *testing.T) {
	for _, v := range []string{"1.38.3-20261129-0010", "v1.2.3", "2.0.0"} {
		if !IsReleaseVersion(v) {
			t.Fatalf("IsReleaseVersion(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"dev", "", "not-a-release", "1.2"} {
		if IsReleaseVersion(v) {
			t.Fatalf("IsReleaseVersion(%q) = true, want false", v)
		}
	}
}
