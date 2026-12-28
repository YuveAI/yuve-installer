package main

import (
	"testing"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func TestWindowSize(t *testing.T) {
	cases := [][4]int{
		{1920, 1080, 1440, 810},
		{2560, 1440, 1920, 1080},
		{1280, 800, 960, 600},
		{1024, 768, 768, 576},
		{800, 500, 640, 420},
	}
	for _, c := range cases {
		w, h := windowSize(c[0], c[1])
		if w != c[2] || h != c[3] {
			t.Errorf("windowSize(%d, %d) = %dx%d, want %dx%d", c[0], c[1], w, h, c[2], c[3])
		}
	}
}

func TestPickScreen(t *testing.T) {
	mk := func(w int, current, primary bool) runtime.Screen {
		s := runtime.Screen{IsCurrent: current, IsPrimary: primary}
		s.Size.Width, s.Size.Height = w, 1000
		return s
	}
	if _, ok := pickScreen([]runtime.Screen{{}}); ok {
		t.Fatal("empty screen accepted")
	}
	if s, _ := pickScreen([]runtime.Screen{mk(1, false, true), mk(2, true, false)}); s.Size.Width != 2 {
		t.Fatal("current screen not chosen")
	}
	if s, _ := pickScreen([]runtime.Screen{mk(1, false, false), mk(2, false, true)}); s.Size.Width != 2 {
		t.Fatal("primary screen not chosen")
	}
}
