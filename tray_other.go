//go:build !windows

package main

import "context"

func (a *App) setupSystemTray(context.Context) {}

func (a *App) stopSystemTray() {}

func rememberWindowPlacement() {}

func restoreWindowPlacement() {}

func refreshWindowLayout() {}

func hideMinimizedToTray() {}

func prepareWindowForShow() {}
