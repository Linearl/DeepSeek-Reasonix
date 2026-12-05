package main

import (
	"log/slog"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/event"
)


// The WithID entry points correlate one optimistic desktop user item with the
// raw TurnDone produced by the turn that this call actually admits.
func (a *App) SubmitToTabWithID(tabID, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	return a.submitToTab(tabID, input, false, submissionID)
}

func (a *App) SubmitDisplayToTabWithID(tabID, display, input, submissionID string) error {
	return a.submitDisplayToTab(tabID, display, input, submissionID)
}

func (a *App) submitDisplayToTab(tabID, display, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitDisplay(display, input) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: a stale write authority dropped this input at the gate; heal and
	// retry once on a fresh admission (see turn_write_authority_retry.go).
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitDisplay(display, input)
	})
	return nil
}

func (a *App) SubmitDeliveryRecoveryToTabWithID(tabID, display, input, submissionID string) error {
	return a.submitDeliveryRecoveryToTab(tabID, display, input, submissionID)
}

func (a *App) submitDeliveryRecoveryToTab(tabID, display, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitDeliveryRecovery(display, input) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: the banner "inputs that did not reach the conversation" resend
	// rides this surface — the same stale heal + single retry applies, so the
	// recovery itself must not die on the very gate it recovers from.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitDeliveryRecovery(display, input)
	})
	return nil
}

func (a *App) SubmitInvocationsToTabWithID(tabID, display, input string, invocations []InvocationRequest, submissionID string) error {
	return a.submitInvocationsToTab(tabID, display, input, invocations, submissionID)
}

func (a *App) submitInvocationsToTab(tabID, display, input string, invocations []InvocationRequest, submissionID string) error {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	requests := controlInvocationRequests(invocations)
	timedSubmitStage("controller_submit", func() {
		ctrl.SubmitInvocationDisplay(display, input, requests)
	})
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: same stale heal + single retry as the other WithID surfaces.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitInvocationDisplay(display, input, requests)
	})
	return nil
}

func (a *App) SubmitInitialGoalToTabWithID(
	tabID, goal, display, input string,
	invocations []InvocationRequest,
	collaborationMode, toolApprovalMode, submissionID string,
) ([]string, error) {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return []string{}, err
	}
	return a.submitInitialGoalToLocalTab(
		tabID, toolApprovalMode, goal, display, input, invocations, submissionID,
	)
}

func (a *App) SubmitEditedDisplayToTabWithID(tabID, display, input, original, submissionID string) error {
	return a.submitEditedDisplayToTab(tabID, display, input, original, submissionID)
}

func (a *App) submitEditedDisplayToTab(tabID, display, input, original, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitEditedDisplay(display, input, original) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: same stale heal + single retry as the other WithID surfaces.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitEditedDisplay(display, input, original)
	})
	return nil
}
