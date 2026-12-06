//go:build !windows

package devtools

// PublishCDPDebugEndpoint is a no-op outside Windows: the CDP debug-port
// switch (task 342 / tl1901) only arms the WebView2 browser, which is a
// Windows-only surface. The switch still renders and persists on other
// platforms so the settings stay consistent across sync; it simply has no
// effect there.
func PublishCDPDebugEndpoint() {}

// clearStaleWebView2DebugPortFiles is a no-op outside Windows: there is no
// WebView2 user-data folder and no DevToolsActivePort file to clear.
func clearStaleWebView2DebugPortFiles() {}
