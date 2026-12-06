package session

// session_auto_ai_title_test.go — 包143 manage 簇二刷 M3b 随件（破坏即红）。
//
// 钉迁移面实读到的语义：一次性去重集（记一次即生效、重置即清空）、依据摘要
// （稳定、8 字节、随转写变化、输入前缀原值）、标题模型开关（无配置=关）。

import (
	"crypto/sha256"
	"sync"
	"testing"
)

// One title request per session per process: once remembered it stays done;
// the reset hands back a clean set.
func TestAutoAITitleDoneSetIsOneShotPerSession(t *testing.T) {
	ResetAutoAITitleDoneForTest()
	t.Cleanup(ResetAutoAITitleDoneForTest)
	if AutoAITitleAlreadyDone("s1") {
		t.Fatal("a session was already done before anything ran")
	}
	RememberAutoAITitleDone("s1")
	if !AutoAITitleAlreadyDone("s1") {
		t.Fatal("a remembered session must read as done — a failed request must not retry-storm the title model")
	}
	if AutoAITitleAlreadyDone("s2") {
		t.Fatal("the done-marker leaked onto another session")
	}
	ResetAutoAITitleDoneForTest()
	if AutoAITitleAlreadyDone("s1") {
		t.Fatal("reset must clear the done-set")
	}
}

// The basis digest feeds the registry's dedupe gate: same transcript, same
// digest; different transcript, different digest.
func TestTitleBasisDigestIsStableAndTranscriptBound(t *testing.T) {
	a, again := TitleBasisDigest("please refactor the parser"), TitleBasisDigest("please refactor the parser")
	b := TitleBasisDigest("please refactor the parser, again")
	if len(a) != 8 {
		t.Fatalf("digest length = %d, want 8", len(a))
	}
	if string(a) != string(again) {
		t.Fatalf("digest is not stable: %x vs %x", a, again)
	}
	if string(a) == string(b) {
		t.Fatalf("two different transcripts produced one digest %x", a)
	}
	// The input framing is part of the persisted proposal: pin it literally.
	sum := sha256.Sum256([]byte("ai-title v1: please refactor the parser"))
	if string(a) != string(sum[:8]) {
		t.Fatalf("digest = %x, want sha256(\"ai-title v1: <transcript>\")[:8] = %x", a, sum[:8])
	}
}

// With no title model configured the whole chain is off — the shipped
// default. The once-resolved gate is process-wide, so it is reset in place
// (a fresh zero Once; a used Once must not be copied) and stays resolved-off
// for the rest of this package's test run — nothing else in the package reads it.
func TestTitleModelConfiguredReadsOffWithoutConfig(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir()) // never the developer's real config dir
	titleModelResolvedOnce = sync.Once{}
	titleModelResolved = false
	if TitleModelConfigured() {
		t.Fatal("title model reported configured with an empty config dir; want off (the zero-distraction default)")
	}
}
