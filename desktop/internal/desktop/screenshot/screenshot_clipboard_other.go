//go:build !windows

package screenshot

import "fmt"

// Non-Windows stub: the tl 1088 clipboard-image write is a Windows syscall
// path; other platforms keep the frontend's navigator.clipboard fallback.
func WriteClipboardImageDataURL(dataURL string) error {
	return fmt.Errorf("clipboard image copy is only implemented on Windows (tl 1088)")
}
