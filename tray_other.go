//go:build !windows

package main

import "context"

func (a *App) setupSystemTray(context.Context) {}

func (a *App) stopSystemTray() {}
