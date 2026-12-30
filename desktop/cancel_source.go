package main

import "reasonix/internal/control"

// cancelCtrlWithSource cancels ctrl's turn and names the origin in the
// controller's "cancel requested" log line (tl2602 D1). ctrl is typed as the
// SessionAPI port, which deliberately does not carry CancelFrom — test fakes
// embed the port and would panic on a method the embedded nil value lacks — so
// the origin rides a type assertion instead. A ctrl without CancelFrom (a fake,
// an older controller) falls back to the plain Cancel: same behavior, only the
// log line loses its origin, which is exactly the pre-tl2602 state.
func cancelCtrlWithSource(ctrl control.SessionAPI, source string) {
	if c, ok := ctrl.(interface{ CancelFrom(source string) }); ok {
		c.CancelFrom(source)
		return
	}
	ctrl.Cancel()
}
