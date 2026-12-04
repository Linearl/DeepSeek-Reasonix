//go:build windows

package open

import (
	"strings"
	"testing"
)

func TestNormalizeLocalOpenPathRejectsDriveLessWindowsFileURL(t *testing.T) {
	for _, value := range []string{"file:///report.md", "file:///dir/report.md"} {
		if got, err := NormalizeLocalOpenPath(value); err == nil || !strings.Contains(err.Error(), "not absolute") {
			t.Errorf("NormalizeLocalOpenPath(%q) = (%q, %v), want not-absolute error", value, got, err)
		}
	}
}
