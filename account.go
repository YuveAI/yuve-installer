package main

import (
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/YuveAI/yuve-installer/internal/auth"
)

func (a *App) openBrowser(url string) {
	if a.ctx != nil {
		runtime.BrowserOpenURL(a.ctx, url)
	}
}

// GetAuth returns the account state.
func (a *App) GetAuth() auth.State { return a.account.State() }

// StartDeviceAuth opens the browser sign-in; changes arrive as auth:changed events.
func (a *App) StartDeviceAuth() (auth.State, error) {
	st, _ := a.account.StartDeviceAuth()
	return st, nil
}

// CancelDeviceAuth abandons a pending sign-in.
func (a *App) CancelDeviceAuth() auth.State { return a.account.Cancel() }

// SignOut ends the shared sign-in on this computer.
func (a *App) SignOut() (auth.State, error) { return a.account.SignOut() }

// OpenAccount opens the Yuve website.
func (a *App) OpenAccount() { a.openBrowser(auth.DefaultServer) }
