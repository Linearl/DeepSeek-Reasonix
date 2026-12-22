package builtin

import (
	"strings"
	"testing"
)

// tl2418 R4 (A5): the three writers that accept source_token must tell the
// model the token is optional — omit it and the host checks the write against
// every window read this turn; a cited token must cover every line the write
// replaces. Losing the sentence from any schema fails here (破坏即红).
func TestSourceTokenSchemasNameTheOmitExit(t *testing.T) {
	const marker = "omit it and the host checks this write against every window you have read this turn"
	for _, tc := range []struct {
		name   string
		schema string
	}{
		{"multi_edit", string(multiEdit{}.Schema())},
		{"edit_file", string(editFile{}.Schema())},
		{"write_file", string(writeFile{}.Schema())},
	} {
		if !strings.Contains(tc.schema, marker) {
			t.Fatalf("%s schema lost the omit-source_token guidance (tl2418 R4):\n%s", tc.name, tc.schema)
		}
	}
}
