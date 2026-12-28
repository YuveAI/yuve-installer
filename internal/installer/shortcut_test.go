package installer

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func iconManager(status int, body []byte, location string) *Manager {
	m := New(nil)
	m.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		h := http.Header{}
		if location != "" && r.URL.Host == "yuve.dev" {
			h.Set("Location", location)
			return &http.Response{StatusCode: 302, Header: h, Body: io.NopCloser(bytes.NewReader(nil)), Request: r}, nil
		}
		return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
	})}
	return m
}

func testICO(t *testing.T) []byte {
	b, err := os.ReadFile(filepath.Join("..", "..", "catalog", "icons", "yuve-harness.ico"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const iconURL = "https://yuve.dev/installer/icons/yuve-harness.ico"

func TestShortcutIcon(t *testing.T) {
	ico := testICO(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "yuve.cmd")
	p := catalog.Product{ShortcutIconURL: iconURL}
	got := iconManager(200, ico, "").shortcutIcon(context.Background(), p, dir, exe)
	path := filepath.Join(dir, "shortcut.ico")
	if got != path+",0" {
		t.Fatalf("icon %q", got)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, ico) {
		t.Fatal("icon not stored")
	}
	big := append(append([]byte{}, ico...), make([]byte, maxIconBytes)...)
	cases := map[string]*Manager{
		"404":       iconManager(404, ico, ""),
		"not ico":   iconManager(200, []byte("<html>nope</html>"), ""),
		"truncated": iconManager(200, ico[:40], ""),
		"too big":   iconManager(200, big, ""),
		"redirect":  iconManager(200, ico, "https://example.com/x.ico"),
	}
	for name, m := range cases {
		d := t.TempDir()
		if got := m.shortcutIcon(context.Background(), p, d, exe); got != exe+",0" {
			t.Errorf("%s: icon %q", name, got)
		}
		if exists(filepath.Join(d, "shortcut.ico")) {
			t.Errorf("%s: icon stored", name)
		}
	}
	for _, u := range []string{"", "https://example.com/x.ico"} {
		if got := iconManager(200, ico, "").shortcutIcon(context.Background(), catalog.Product{ShortcutIconURL: u}, t.TempDir(), exe); got != exe+",0" {
			t.Errorf("%q: icon %q", u, got)
		}
	}
}

func TestInstallShortcut(t *testing.T) {
	var made []shortcut
	var removed []string
	w, d := writeShortcut, deleteShortcut
	writeShortcut = func(s shortcut) error { made = append(made, s); return nil }
	deleteShortcut = func(n string) { removed = append(removed, n) }
	t.Cleanup(func() { writeShortcut, deleteShortcut = w, d })

	dir := t.TempDir()
	exe := filepath.Join(dir, "bin", "yuve.cmd")
	p := catalog.Product{ID: "yuve-harness", Name: "Yuve Harness", Kind: "harness", ShortcutName: "Harness CLI", ShortcutIconURL: iconURL, LaunchArgs: []string{"--tui"}}
	cfg := &config.Config{Products: map[string]config.Installed{"yuve-harness": {Path: dir, Shortcut: "Old"}}}
	name, err := iconManager(200, testICO(t), "").installShortcut(context.Background(), cfg, p, dir, exe)
	if err != nil || name != "Harness CLI" || len(made) != 1 {
		t.Fatalf("%q %v", name, err)
	}
	s := made[0]
	if s.Icon != filepath.Join(dir, "shortcut.ico")+",0" || filepath.Base(s.Target) != "cmd.exe" || s.Args != `/k ""`+exe+`" --tui"` {
		t.Fatalf("shortcut %+v", s)
	}
	if len(removed) != 1 || removed[0] != "Old" {
		t.Fatalf("removed %v", removed)
	}
	if got := installedShortcut(config.Installed{Path: dir}, p); got != "" {
		t.Fatalf("legacy harness shortcut %q", got)
	}
	desk := shortcutFor(catalog.Product{Name: "D", Kind: "desktop"}, dir, "D.exe", "D.exe,0")
	if desk.Target != "D.exe" || desk.Args != "" || desk.Name != "D" {
		t.Fatalf("desktop %+v", desk)
	}
}
