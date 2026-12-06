package main

import (
	"fmt"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"reasonix/internal/plugin"
)







var (
	desktopAuthorizeHTTPMCP        = plugin.AuthorizeHTTPMCP
	desktopOpenMCPAuthorizationURL = func(a *App, rawURL string) error {
		if a == nil || a.ctx == nil {
			return fmt.Errorf("desktop runtime is not ready to open the authorization page")
		}
		runtime.BrowserOpenURL(a.ctx, rawURL)
		return nil
	}
)




