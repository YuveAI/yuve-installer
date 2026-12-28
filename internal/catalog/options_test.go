package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withProduct(t *testing.T, extra map[string]any, top map[string]any) (*Catalog, error) {
	t.Helper()
	p := map[string]any{"id": "tool", "name": "Tool", "kind": "desktop", "download": "https://yuve.dev/t.zip", "installSubdir": "tool", "executable": "tool.exe"}
	for k, v := range extra {
		p[k] = v
	}
	doc := map[string]any{"schema": 1, "products": []any{p}}
	for k, v := range top {
		doc[k] = v
	}
	b, _ := json.Marshal(doc)
	return Parse(b)
}

func TestIconURLAllowlist(t *testing.T) {
	ok := "https://yuve.dev/installer/icons/yuve-harness.svg"
	c, err := withProduct(t, map[string]any{"iconUrl": ok}, nil)
	if err != nil || c.Products[0].IconURL != ok {
		t.Fatalf("valid icon dropped: %v", err)
	}
	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "http://yuve.dev/a.svg", "https://example.com/a.svg",
		"https://yuve.dev.example.com/a.svg", "https://yuve.dev@example.com/a.svg", "https://yuve.dev:8443/a.svg",
		"https://yuve.dev/a.svg\" onerror=\"x", "<img src=x>", "https://yuve.dev/", "https://yuve.dev/../a.svg", "https://yuve.dev\\@example.com/"} {
		c, err := withProduct(t, map[string]any{"iconUrl": bad}, nil)
		if err != nil || c.Products[0].IconURL != "" {
			t.Errorf("icon %q accepted (%v)", bad, err)
		}
	}
}

func TestShortcutName(t *testing.T) {
	c, err := withProduct(t, nil, nil)
	if err != nil || c.Products[0].Shortcut() != "Tool" {
		t.Fatalf("default shortcut: %v", err)
	}
	c, err = withProduct(t, map[string]any{"shortcutName": "My Tool"}, nil)
	if err != nil || c.Products[0].Shortcut() != "My Tool" {
		t.Fatalf("custom shortcut: %v", err)
	}
	for _, bad := range []string{"a/b", "a\\b", "..", "a..b", "a\nb", "a\x00b", "a:b", "CON", "name.", " lead", "a\u2019b"} {
		if _, err := withProduct(t, map[string]any{"shortcutName": bad}, nil); err == nil {
			t.Errorf("shortcut %q accepted", bad)
		}
	}
}

func TestLaunchOptions(t *testing.T) {
	c, err := withProduct(t, map[string]any{"launchArgs": []string{"--flag", "a b"}, "env": map[string]string{"GOOD": "1", "": "x", "A=B": "y"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Products[0]
	if len(p.LaunchArgs) != 2 || p.LaunchArgs[1] != "a b" || len(p.Env) != 1 || p.Env["GOOD"] != "1" {
		t.Fatalf("options: %+v", p)
	}
	h := map[string]any{"kind": "harness", "installer": "https://yuve.dev/install.ps1", "executable": "bin/yuve.cmd", "launchArgs": []string{"--tui"}}
	if _, err := withProduct(t, h, nil); err != nil {
		t.Fatal(err)
	}
	h["launchArgs"] = []string{"x&calc"}
	if _, err := withProduct(t, h, nil); err == nil {
		t.Fatal("shell metacharacter accepted for a console product")
	}
}

func TestMinLauncherVersion(t *testing.T) {
	cases := []struct {
		min, cur string
		want     bool
	}{
		{"", "1.0.0", false}, {"1.0.0", "1.0.0", false}, {"1.0", "1.0.0", false}, {"0.9.9", "1.0.0", false},
		{"1.0.1", "1.0.0", true}, {"1.10.0", "1.9.0", true}, {"2", "1.9.9", true},
	}
	for _, tc := range cases {
		c, err := withProduct(t, nil, map[string]any{"minLauncherVersion": tc.min})
		if err != nil {
			t.Fatal(err)
		}
		if got := c.NeedsNewerLauncher(tc.cur); got != tc.want {
			t.Errorf("min %q current %q = %v", tc.min, tc.cur, got)
		}
	}
	if _, err := withProduct(t, nil, map[string]any{"minLauncherVersion": "soon"}); err == nil {
		t.Fatal("invalid version accepted")
	}
}

func TestNotice(t *testing.T) {
	c, err := withProduct(t, nil, map[string]any{"notice": map[string]string{"text": " Hello ", "url": "https://yuve.dev/news"}})
	if err != nil || c.Notice == nil || c.Notice.Text != "Hello" || c.Notice.URL != "https://yuve.dev/news" {
		t.Fatalf("notice: %+v %v", c, err)
	}
	for _, bad := range []string{"javascript:alert(1)", "https://example.com/", "file:///c:/x"} {
		c, err := withProduct(t, nil, map[string]any{"notice": map[string]string{"text": "Hi", "url": bad}})
		if err != nil || c.Notice == nil || c.Notice.URL != "" {
			t.Errorf("notice URL %q accepted", bad)
		}
	}
	c, err = withProduct(t, nil, map[string]any{"notice": map[string]string{"text": "  "}})
	if err != nil || c.Notice != nil {
		t.Fatal("empty notice kept")
	}
}

func TestPublishedCatalogOptions(t *testing.T) {
	dir := filepath.Join("..", "..", "catalog")
	data, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range c.Products {
		for _, u := range []string{p.IconURL, p.ShortcutIconURL} {
			if name, ok := strings.CutPrefix(u, "https://yuve.dev/installer/icons/"); ok {
				if _, err := os.Stat(filepath.Join(dir, "icons", name)); err != nil {
					t.Errorf("%s: missing icon %s", p.ID, name)
				}
			}
		}
	}
}

func TestShortcutIconURLAllowlist(t *testing.T) {
	ok := "https://yuve.dev/installer/icons/yuve-harness.ico"
	c, err := withProduct(t, map[string]any{"shortcutIconUrl": ok}, nil)
	if err != nil || c.Products[0].ShortcutIconURL != ok {
		t.Fatalf("valid shortcut icon dropped: %v", err)
	}
	for _, bad := range []string{"http://yuve.dev/a.ico", "https://example.com/a.ico", "file:///c:/a.ico", "javascript:alert(1)", "https://yuve.dev.example.com/a.ico"} {
		c, err := withProduct(t, map[string]any{"shortcutIconUrl": bad}, nil)
		if err != nil || c.Products[0].ShortcutIconURL != "" {
			t.Errorf("shortcut icon %q accepted (%v)", bad, err)
		}
	}
}

func TestConsoleExecutableValidation(t *testing.T) {
	base := `{"schema":1,"products":[{"id":"yuve-harness","name":"Yuve Harness","kind":"harness","installer":"https://yuve.dev/install.ps1","installSubdir":"harness","executable":"bin/Yuve Harness.exe","consoleExecutable":%q}]}`
	c, err := Parse([]byte(fmt.Sprintf(base, "bin/yuve.cmd")))
	if err != nil || c.Products[0].ConsoleExecutable != "bin/yuve.cmd" {
		t.Fatalf("valid consoleExecutable rejected: %v", err)
	}
	for _, bad := range []string{"../yuve.cmd", "C:/yuve.cmd", "/bin/yuve.cmd", "bin/../../x.cmd"} {
		if _, err := Parse([]byte(fmt.Sprintf(base, bad))); err == nil {
			t.Errorf("unsafe consoleExecutable %q accepted", bad)
		}
	}
}
