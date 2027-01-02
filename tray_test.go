package main

import "testing"

func TestHideInsteadOfQuit(t *testing.T) {
	if hideInsteadOfQuit(false, true) != true {
		t.Fatal("close should hide while the tray icon is available")
	}
	if hideInsteadOfQuit(true, true) {
		t.Fatal("quit must close the window")
	}
	if hideInsteadOfQuit(false, false) {
		t.Fatal("without a tray icon the window must close normally")
	}
}

func TestTrayIconDataLayout(t *testing.T) {
	if size := notifyIconDataSize(); size < 952 {
		t.Fatalf("NOTIFYICONDATA is too small: %d", size)
	}
}
