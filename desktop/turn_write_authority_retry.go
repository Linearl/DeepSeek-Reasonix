package main

import (
	"time"

	"reasonix/internal/control"
)

// tl1342: the desktop UI send surface (submitToTabResult and the WithID
// wrappers) hands input to the controller's void Submit* contracts. When the
// controller's write authority is stale, the control-layer admission gates
// (submitCommandOrTurn / admitGuardedTurn — the tl1311 family) refuse the
// input BEFORE admission and drop it with a warn notice only: the frontend
// sees "Send failed", the banner catches the message, and the user must press
// resend by hand (20261101 20:24 现场: 宿主 restart 后连发 4 条全部 Send
// failed, 全靠兜底横幅人工重发). This file is the UI-send sibling of the
// tl1201 save-path heal and the tl1311 pump heal: detect the refusal right
// after the submit call, repair the tab's write authority through the shared
// repair core, and retry the submission exactly once on a fresh admission.

// staleWriteAuthoritySubmitRetryCooldown is the settle beat between the heal
// and the single retry. The repair itself is synchronous (fresh generation
// from the held lease, or takeover + rebind), so the cooldown only spaces the
// retry away from a concurrent rebinder (startup rebuild, tab switch) landing
// in the same instant. var 以便测试收窄。
var staleWriteAuthoritySubmitRetryCooldown = 300 * time.Millisecond

// noticeWriteAuthorityAutoRetried tells the user why their message needed a
// beat before running — the refusal notice the dropped first attempt already
// emitted ("no longer writable — close and reopen") is stale advice the moment
// the retry succeeds, so it must not be the last word on the stream.
// tl1296: the code lets the desktop frontend replace it with the localized
// copy that names the app-crash recovery state (notice.writeAuthorityRecovered,
// en/zh/zh-TW); other frontends keep this English line.
const noticeWriteAuthorityAutoRetried = "the session's write access had gone stale — it was restored automatically and your message is running now"

// noticeCodeWriteAuthorityRecovered is the stable notice code shared by the
// desktop auto-recovered corrections (tl1342 submit surface and the tl1296
// inbox retry surface).
const noticeCodeWriteAuthorityRecovered = "write_authority_auto_recovered"

// submissionRefusedByStaleWriteAuthority reports whether the controller that
// just swallowed a submission did so at its write-authority gate. The gates
// run before turn admission, so a stale/missing verdict immediately after the
// submit call proves the input never became a turn. Controllers without the
// probe (test fakes) report false — their behavior is unchanged.
func submissionRefusedByStaleWriteAuthority(ctrl control.SessionAPI) bool {
	if ctrl == nil {
		return false
	}
	probe, ok := ctrl.(interface{ WriteAuthorityReady() error })
	if !ok {
		return false
	}
	return isSessionWriteAuthorityError(probe.WriteAuthorityReady())
}


