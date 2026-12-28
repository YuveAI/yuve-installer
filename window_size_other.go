//go:build !windows

package main

// initialWindowSize is the size the window is created with. Outside Windows the
// launcher only runs in tests, so the default size is kept.
func initialWindowSize() (int, int) { return 700, 440 }
