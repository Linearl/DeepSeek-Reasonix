package agent

import "testing"

func TestSteerAdmissionClosedIntakeTL2507(t *testing.T) {
	a := &Agent{steerRunActive: true}
	if !a.AdmitSteerItem(func() (string, func() (SteerPayload, error)) {
		return "", nil
	}) || !a.closeSteerIntakeIfIdle() {
		t.Fatal("unsuccessful commit left a phantom steer in the run")
	}
	if a.AdmitSteerItem(func() (string, func() (SteerPayload, error)) {
		t.Fatal("closed run must never invoke the durable commit")
		return "", nil
	}) {
		t.Fatal("admission after intake close")
	}
}
