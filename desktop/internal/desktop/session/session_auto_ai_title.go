package session

// session_auto_ai_title.go — 包143 manage 簇二刷 M3b：自动 AI 命名的包级状态半（迁自根
// session_auto_ai_title.go；分层归属=域服务）。maybeKick/commit 两个 App 方法留根
// （desktop/session_auto_ai_title.go，宿主面：bootContext/updateOpenTopicTitle/
// updateTopicSessionTitles/emitProjectTree*）。可变 seam（AutoAITitleGenerate /
// TitleModelConfigured）按 tl2010e §4-6 直指赋值，禁值拷贝别名。注释随符号走，原文零改动。

// tl1692: automatic AI session naming. When the user configures
// `agent.title_model` (a canonical provider/model ref), the desktop fires ONE
// parallel bounded title request per session — on the first autosave pass that
// sees a user turn, i.e. while the first answer is still streaming, mirroring
// the torch reference semantics ("ask the title model in parallel the moment
// the first message goes out; the sidebar shows the real name before the
// answer finishes").
//
// Zero-distraction default: with `agent.title_model` unset (the shipped
// default) every gate below closes before anything runs — no goroutine, no
// provider call, no UI change; behaviour is byte-identical to the pre-tl1692
// heuristic-only chain. A manual rename always wins: the manual-title guard
// here mirrors the heuristic chain's, and the result commits through the
// auto-title registry channel (source=auto, never manual).
//
// Non-goals honored: no batch renaming, no remote title service, no prompt
// into the conversation — the request rides the bounded no-tool title face
// (control.GenerateSessionTitle) the manual AI-rename action already uses.

import (
	"context"
	"crypto/sha256"
	"strings"
	"sync"

	"reasonix/internal/config"
	"reasonix/internal/control"
)

// autoAITitleStage is the proposal stage automatic AI titles commit with. The
// registry's anti-regression gate (shouldApplyAutoTopicTitle) only accepts
// proposals at a stage >= the recorded one, and the heuristic chain uses
// stages 1/3 — so a committed AI name (stage 9) is never silently overwritten
// by a later heuristic proposal of the same session.
const AutoAITitleStage = 9

// autoAITitleSeam indirection so tests pin the title generation without a
// provider (the manual AI-rename face runs through the same method).
var AutoAITitleGenerate = func(ctx context.Context, ctrl *control.Controller, transcript string) (string, error) {
	return ctrl.GenerateSessionTitle(ctx, transcript)
}

// autoAITitleDone records the sessions the automatic AI naming already ran
// for — one title request per session per process, success or failure (a
// failed request must not retry-storm the title model on every autosave).
// In-process only: after a restart the first pass re-arms once, matching the
// heuristic identity memo's restart semantics.
var (
	autoAITitleMu   sync.Mutex
	autoAITitleSeen = map[string]struct{}{}
)

func AutoAITitleAlreadyDone(sessionPath string) bool {
	autoAITitleMu.Lock()
	defer autoAITitleMu.Unlock()
	_, ok := autoAITitleSeen[sessionPath]
	return ok
}

func RememberAutoAITitleDone(sessionPath string) {
	autoAITitleMu.Lock()
	autoAITitleSeen[sessionPath] = struct{}{}
	autoAITitleMu.Unlock()
}

// ResetAutoAITitleDoneForTest resets the one-shot dedup set (root-side white-box
// test seam: root tests reassign via this entry instead of poking the
// unexported map — 判例 tl2010e §4-15：白盒测试缝只加这一个导出).
func ResetAutoAITitleDoneForTest() {
	autoAITitleMu.Lock()
	autoAITitleSeen = map[string]struct{}{}
	autoAITitleMu.Unlock()
}

// titleModelConfigured reports whether agent.title_model is set — the single
// on/off switch for the whole automatic naming chain. The value is resolved
// once per process: the switch gates a controller-snapshot-based face (the
// title model itself binds at boot), so a config edit takes effect on restart
// — the same restart semantics as agent.title_model's model resolution — and
// the autosave title path (which runs on every snapshot pass) must not pay a
// config.Load (disk migration included) per pass. A broken config reads as
// OFF (availability first). A var so tests pin the gate without touching the
// user's real config.
var (
	titleModelResolvedOnce sync.Once
	titleModelResolved     bool
	TitleModelConfigured   = func() bool {
		titleModelResolvedOnce.Do(func() {
			cfg, err := config.Load()
			if err == nil && cfg != nil {
				titleModelResolved = strings.TrimSpace(cfg.Agent.TitleModel) != ""
			}
		})
		return titleModelResolved
	}
)

// titleBasisDigest is the basis hash input for automatic AI titles: a stable
// digest of the transcript the title was generated from (same transcript =>
// same proposal => the registry's BasisHash gate deduplicates).
func TitleBasisDigest(transcript string) []byte {
	sum := sha256.Sum256([]byte("ai-title v1: " + transcript))
	return sum[:8]
}
