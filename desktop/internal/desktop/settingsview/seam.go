package settingsview

import "reasonix/desktop/internal/desktop/tabcore"

// readFileUTF8 mirrors the desktop root test seam (tabcore_shims.go):
// package-local indirection so domain tests can stub file reads.
var readFileUTF8 = tabcore.ReadFileUTF8
