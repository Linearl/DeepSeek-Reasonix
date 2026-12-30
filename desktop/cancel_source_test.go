package main

import (
	"testing"

	"reasonix/internal/control"
)

// tl2602 D1 desktop hop: the origin reaches the controller's cancel line when
// the controller supports CancelFrom, and a runtime without it (a test fake
// embedding the SessionAPI port, an older controller) still cancels through
// the plain path instead of panicking on a nil embedded method.
type cancelSourceRecorder struct {
	control.SessionAPI // embedded on purpose: only CancelFrom/Cancel are reached
	gotSource          string
	cancelled          bool
}

func (r *cancelSourceRecorder) CancelFrom(source string) {
	r.gotSource = source
	r.cancelled = true
}

type plainCancelOnly struct {
	control.SessionAPI
	cancelled bool
}

func (r *plainCancelOnly) Cancel() { r.cancelled = true }

func TestCancelCtrlWithSourcePassesOriginWhenSupported(t *testing.T) {
	rec := &cancelSourceRecorder{}
	cancelCtrlWithSource(rec, control.CancelSourceRemoteSession)
	if !rec.cancelled || rec.gotSource != control.CancelSourceRemoteSession {
		t.Fatalf("recorder = cancelled:%v source:%q, want the origin forwarded", rec.cancelled, rec.gotSource)
	}
}

func TestCancelCtrlWithSourceFallsBackToPlainCancel(t *testing.T) {
	rec := &plainCancelOnly{}
	cancelCtrlWithSource(rec, control.CancelSourceStopButton)
	if !rec.cancelled {
		t.Fatal("a runtime without CancelFrom must still be cancelled through Cancel")
	}
}
