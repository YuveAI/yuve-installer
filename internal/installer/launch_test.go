package installer

import (
	"slices"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

func TestDesktopCommand(t *testing.T) {
	t.Setenv("YUVE_TEST_KEEP", "base")
	t.Setenv("YUVE_TEST_MODE", "old")
	p := catalog.Product{ID: "yuve-desktop", Kind: "desktop", LaunchArgs: []string{"--open", "a b; c"},
		Env: map[string]string{"YUVE_TEST_MODE": "new", "": "x", "BAD=KEY": "y"}}
	cmd := desktopCommand(p, "dir", "Yuve.exe")
	if !slices.Equal(cmd.Args, []string{"Yuve.exe", "--open", "a b; c"}) || cmd.Dir != "dir" {
		t.Fatalf("args %q dir %q", cmd.Args, cmd.Dir)
	}
	if !slices.Contains(cmd.Env, "YUVE_TEST_KEEP=base") || !slices.Contains(cmd.Env, "YUVE_TEST_MODE=new") || slices.Contains(cmd.Env, "YUVE_TEST_MODE=old") {
		t.Fatal("environment not merged")
	}
	for _, kv := range cmd.Env {
		if kv == "=x" || kv == "BAD=KEY=y" {
			t.Fatalf("invalid variable %q", kv)
		}
	}
	plain := desktopCommand(catalog.Product{}, "dir", "Yuve.exe")
	if len(plain.Args) != 1 || plain.Env != nil {
		t.Fatal("default launch changed")
	}
}

func TestConsoleCommand(t *testing.T) {
	p := catalog.Product{ID: "yuve-harness", Name: "Yuve Harness", Kind: "harness"}
	want := []string{"cmd.exe", "/c", "start", "Yuve Harness", "/D", "dir", "cmd.exe", "/k", "yuve.cmd"}
	if got := consoleCommand(p, "dir", "yuve.cmd").Args; !slices.Equal(got, want) {
		t.Fatalf("default console %q", got)
	}
	p.LaunchArgs, p.Env = []string{"--tui"}, map[string]string{"YUVE_TEST_X": "1"}
	cmd := consoleCommand(p, "dir", "yuve.cmd")
	if !slices.Equal(cmd.Args, append(want, "--tui")) || !slices.Contains(cmd.Env, "YUVE_TEST_X=1") {
		t.Fatalf("console %q", cmd.Args)
	}
}

func TestInstalledShortcut(t *testing.T) {
	p := catalog.Product{Name: "Tool", ShortcutName: "New"}
	if got := installedShortcut(config.Installed{Path: "d", Shortcut: "Old"}, p); got != "Old" {
		t.Fatal(got)
	}
	if got := installedShortcut(config.Installed{Path: "d"}, p); got != "Tool" {
		t.Fatal(got)
	}
	if got := installedShortcut(config.Installed{}, p); got != "New" {
		t.Fatal(got)
	}
}

func TestOpensInConsole(t *testing.T) {
	cases := []struct {
		kind, exe string
		want      bool
	}{
		{"harness", "bin/yuve.cmd", true},
		{"harness", "bin/Yuve Harness.exe", false},
		{"harness", "YuveHarness.EXE", false},
		{"desktop", "Yuve.exe", false},
	}
	for _, c := range cases {
		if got := opensInConsole(catalog.Product{Kind: c.kind, Executable: c.exe}); got != c.want {
			t.Errorf("%s %s: %v", c.kind, c.exe, got)
		}
	}
	dir := `C:\Yuve\harness`
	gui := catalog.Product{ID: "yuve-harness", Name: "Yuve Harness", Kind: "harness", Executable: "bin/Yuve Harness.exe"}
	s := shortcutFor(gui, dir, dir+`\bin\Yuve Harness.exe`, dir+`\bin\Yuve Harness.exe,0`)
	if s.Target != dir+`\bin\Yuve Harness.exe` || s.Args != "" {
		t.Fatalf("GUI harness shortcut %+v", s)
	}
}
