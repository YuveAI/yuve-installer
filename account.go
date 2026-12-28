package main

import (
	"errors"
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

// StartSignIn opens the browser sign-in in "register" or "login" mode; changes arrive as auth:changed events.
func (a *App) StartSignIn(mode string) (auth.State, error) {
	st, _ := a.account.StartSignIn(mode)
	return st, nil
}

// ReopenSignIn opens the pending browser sign-in again.
func (a *App) ReopenSignIn() { a.account.ReopenBrowser() }

// requireAccount keeps the window's actions behind the mandatory sign-in.
func (a *App) requireAccount() error {
	if a.account.State().Status != "signed_in" {
		return errors.New("Sign in to continue.")
	}
	return nil
}

// CancelDeviceAuth abandons a pending sign-in.
func (a *App) CancelDeviceAuth() auth.State { return a.account.Cancel() }

// SignOut ends the shared sign-in on this computer.
func (a *App) SignOut() (auth.State, error) { return a.account.SignOut() }

// OpenAccount opens the Yuve website.
func (a *App) OpenAccount() { a.openBrowser(auth.DefaultServer) }

// VerifySession checks the stored session with the server.
func (a *App) VerifySession() auth.State { return a.account.VerifySession() }

// VerifySessionIfStale rechecks a signed-in session that was last confirmed over ten minutes ago.
func (a *App) VerifySessionIfStale() auth.State {
	if st := a.account.State(); st.Status != "signed_in" && st.Status != "checking" {
		return st
	}
	return a.account.VerifySessionIfStale()
}

func (a *App) requireFreshAccount() error {
	if err := a.requireAccount(); err != nil {
		return err
	}
	a.account.VerifySessionIfStale()
	return a.requireAccount()
}
