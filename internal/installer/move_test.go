package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

var testProducts = []catalog.Product{
	{ID: "yuve-harness", Name: "Yuve Harness", Kind: "harness", InstallSubdir: "harness", Executable: "bin/yuve.cmd"},
	{ID: "yuve-desktop", Name: "Yuve Desktop", Kind: "desktop", InstallSubdir: "desktop", Executable: "Yuve.exe"},
}

type shortcutLog struct{ made []shortcut }

func stubShortcuts(t *testing.T) *shortcutLog {
	t.Helper()
	log := &shortcutLog{}
	w, d := writeShortcut, deleteShortcut
	writeShortcut = func(s shortcut) error { log.made = append(log.made, s); return nil }
	deleteShortcut = func(string) {}
	t.Cleanup(func() { writeShortcut, deleteShortcut = w, d })
	return log
}

func moveSetup(t *testing.T) (*Manager, string, string) {
	t.Helper()
	root := t.TempDir()
	store := config.Open(filepath.Join(root, "data"))
	install := filepath.Join(root, "Yuve")
	if err := os.MkdirAll(install, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update(func(c *config.Config) error { c.InstallDir = install; return nil }); err != nil {
		t.Fatal(err)
	}
	return New(store), root, install
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func record(t *testing.T, m *Manager, id, path, shortcut string) {
	t.Helper()
	if _, err := m.Store.Update(func(c *config.Config) error {
		c.Products[id] = config.Installed{Version: "1", Path: path, Shortcut: shortcut}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestChangeFolderWithoutInstalls(t *testing.T) {
	stubShortcuts(t)
	m, root, install := moveSetup(t)
	next := filepath.Join(root, "Other")
	plan, err := m.PlanInstallDir(next, testProducts)
	if err != nil || !plan.Changed || plan.Installed != 0 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	got, err := m.ChangeInstallDir(context.Background(), next, testProducts, false)
	if err != nil || got != next {
		t.Fatalf("change %q %v", got, err)
	}
	cfg, _ := m.Store.Load()
	if cfg.InstallDir != next || exists(install) && len(cfg.Products) != 0 {
		t.Fatalf("config %+v", cfg)
	}
	if plan, err := m.PlanInstallDir(next+string(filepath.Separator), testProducts); err != nil || plan.Changed {
		t.Fatalf("same folder reported as changed: %+v %v", plan, err)
	}
}

func installBoth(t *testing.T, m *Manager, install string) {
	h := filepath.Join(install, "harness")
	put(t, filepath.Join(h, "bin", "yuve.cmd"), "@echo off\r\n\"%~dp0..\\install\\venv\\Scripts\\python.exe\"\r\n")
	put(t, filepath.Join(h, "shortcut.ico"), "ico")
	put(t, filepath.Join(h, "install", "venv", "pyvenv.cfg"), "home = "+filepath.Join(h, "install", "python", "cpython")+"\n")
	put(t, filepath.Join(h, "install", "venv", "Lib", "site-packages", "yuve.pth"), filepath.Join(h, "install", "app")+"\n")
	put(t, filepath.Join(h, "install", "venv", "Scripts", "python.exe"), "MZ\x00binary"+h)
	record(t, m, "yuve-harness", h, "Yuve Harness")
	d := filepath.Join(install, "desktop")
	put(t, filepath.Join(d, "Yuve.exe"), "desktop")
	put(t, filepath.Join(d, "data", "app.so"), "so")
	record(t, m, "yuve-desktop", d, "Yuve Desktop")
}

func checkMoved(t *testing.T, m *Manager, install, next string, log *shortcutLog) {
	t.Helper()
	cfg, _ := m.Store.Load()
	if cfg.InstallDir != next {
		t.Fatalf("installDir %q", cfg.InstallDir)
	}
	for id, sub := range map[string]string{"yuve-harness": "harness", "yuve-desktop": "desktop"} {
		if got := cfg.Products[id].Path; got != filepath.Join(next, sub) {
			t.Fatalf("%s path %q", id, got)
		}
		if exists(filepath.Join(install, sub)) {
			t.Fatalf("%s left behind in %s", id, install)
		}
	}
	if !exists(filepath.Join(next, "desktop", "data", "app.so")) || !exists(filepath.Join(next, "harness", "bin", "yuve.cmd")) {
		t.Fatal("moved files missing")
	}
	pth, _ := os.ReadFile(filepath.Join(next, "harness", "install", "venv", "Lib", "site-packages", "yuve.pth"))
	cfgv, _ := os.ReadFile(filepath.Join(next, "harness", "install", "venv", "pyvenv.cfg"))
	if string(pth) != filepath.Join(next, "harness", "install", "app")+"\n" {
		t.Fatalf("yuve.pth %q", pth)
	}
	if string(cfgv) != "home = "+filepath.Join(next, "harness", "install", "python", "cpython")+"\n" {
		t.Fatalf("pyvenv.cfg %q", cfgv)
	}
	found := map[string]shortcut{}
	for _, s := range log.made {
		found[s.Name] = s
	}
	h, ok := found["Yuve Harness"]
	if !ok || h.Dir != filepath.Join(next, "harness") || h.Icon != filepath.Join(next, "harness", "shortcut.ico")+",0" {
		t.Fatalf("harness shortcut %+v", h)
	}
	d, ok := found["Yuve Desktop"]
	if !ok || d.Target != filepath.Join(next, "desktop", "Yuve.exe") || d.Dir != filepath.Join(next, "desktop") {
		t.Fatalf("desktop shortcut %+v", d)
	}
}

func TestMoveInstalledApps(t *testing.T) {
	log := stubShortcuts(t)
	m, root, install := moveSetup(t)
	installBoth(t, m, install)
	next := filepath.Join(root, "Moved")
	plan, err := m.PlanInstallDir(next, testProducts)
	if err != nil || plan.Installed != 2 || !plan.Changed {
		t.Fatalf("plan %+v %v", plan, err)
	}
	if _, err := m.ChangeInstallDir(context.Background(), next, testProducts, false); err == nil {
		t.Fatal("move without confirmation was allowed")
	}
	if cfg, _ := m.Store.Load(); cfg.InstallDir != install {
		t.Fatal("unconfirmed change modified the config")
	}
	if _, err := m.ChangeInstallDir(context.Background(), next, testProducts, true); err != nil {
		t.Fatal(err)
	}
	checkMoved(t, m, install, next, log)
}

func TestMoveAcrossVolumesCopies(t *testing.T) {
	log := stubShortcuts(t)
	m, root, install := moveSetup(t)
	installBoth(t, m, install)
	forceCopyMove = true
	t.Cleanup(func() { forceCopyMove = false })
	next := filepath.Join(root, "OtherVolume")
	if _, err := m.ChangeInstallDir(context.Background(), next, testProducts, true); err != nil {
		t.Fatal(err)
	}
	checkMoved(t, m, install, next, log)
}

func TestMoveRejectsNestedAndConflictingFolders(t *testing.T) {
	stubShortcuts(t)
	m, root, install := moveSetup(t)
	installBoth(t, m, install)
	if _, err := m.PlanInstallDir(filepath.Join(install, "sub"), testProducts); err == nil {
		t.Fatal("nested child folder accepted")
	}
	if _, err := m.PlanInstallDir(root, testProducts); err == nil {
		t.Fatal("parent folder accepted")
	}
	if _, err := m.PlanInstallDir("relative", testProducts); err == nil {
		t.Fatal("relative folder accepted")
	}
	next := filepath.Join(root, "Conflict")
	put(t, filepath.Join(next, "desktop", "other.txt"), "x")
	if _, err := m.PlanInstallDir(next, testProducts); err == nil {
		t.Fatal("conflicting destination accepted")
	}
	if _, err := m.ChangeInstallDir(context.Background(), next, testProducts, true); err == nil {
		t.Fatal("conflicting move succeeded")
	}
	cfg, _ := m.Store.Load()
	if cfg.InstallDir != install || cfg.Products["yuve-desktop"].Path != filepath.Join(install, "desktop") {
		t.Fatalf("config changed after rejected move: %+v", cfg)
	}
	if !exists(filepath.Join(install, "desktop", "Yuve.exe")) || !exists(filepath.Join(install, "harness", "bin", "yuve.cmd")) {
		t.Fatal("files moved despite conflict")
	}
	if !exists(filepath.Join(next, "desktop", "other.txt")) {
		t.Fatal("conflicting destination was modified")
	}
}

func TestMoveRollsBackWhenFilesAreInUse(t *testing.T) {
	stubShortcuts(t)
	m, root, install := moveSetup(t)
	installBoth(t, m, install)
	next := filepath.Join(root, "Locked")
	probeMovableFn = func(src string) error {
		if filepath.Base(src) == "harness" {
			return ErrFilesInUse
		}
		return probeMovable(src)
	}
	t.Cleanup(func() { probeMovableFn = probeMovable })
	_, err := m.ChangeInstallDir(context.Background(), next, testProducts, true)
	if !errors.Is(err, ErrFilesInUse) {
		t.Fatalf("error %v", err)
	}
	cfg, _ := m.Store.Load()
	if cfg.InstallDir != install {
		t.Fatalf("config changed: %+v", cfg)
	}
	for _, id := range []string{"desktop", "harness"} {
		if !exists(filepath.Join(install, id)) {
			t.Fatalf("%s not preserved", id)
		}
		if exists(filepath.Join(next, id)) {
			t.Fatalf("%s left in destination", id)
		}
	}
	pth, _ := os.ReadFile(filepath.Join(install, "harness", "install", "venv", "Lib", "site-packages", "yuve.pth"))
	if string(pth) != filepath.Join(install, "harness", "install", "app")+"\n" {
		t.Fatalf("yuve.pth after rollback %q", pth)
	}
}

func TestFolderChangeBlockedWhileBusy(t *testing.T) {
	stubShortcuts(t)
	m, root, _ := moveSetup(t)
	if err := m.lock("yuve-desktop"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ChangeInstallDir(context.Background(), filepath.Join(root, "X"), testProducts, true); err == nil {
		t.Fatal("folder change allowed during install")
	}
	m.unlock("yuve-desktop")
	m.moving = true
	if err := m.lock("yuve-desktop"); err == nil {
		t.Fatal("install allowed during move")
	}
}

func TestLauncherShortcut(t *testing.T) {
	log := stubShortcuts(t)
	m, root, install := moveSetup(t)
	self := filepath.Join(root, "Downloads", "YuveLauncher.exe")
	put(t, self, "launcher-v1")
	cfg, _ := m.Store.Load()
	target := placeLauncher(self, cfg.InstallDir)
	if target != filepath.Join(install, "YuveLauncher.exe") || !sameContent(self, target) {
		t.Fatalf("placed at %q", target)
	}
	s := launcherShortcut(target)
	if s.Name != "Yuve Launcher" || s.Target != target || s.Dir != install || s.Icon != target+",0" {
		t.Fatalf("shortcut %+v", s)
	}
	// A newer download replaces the installed copy.
	put(t, self, "launcher-v2-longer")
	if placeLauncher(self, install); !sameContent(self, launcherPath(install)) {
		t.Fatal("installed copy not updated")
	}
	// Changing the folder copies the launcher and repoints the shortcut.
	next := filepath.Join(root, "NewHome")
	if _, err := m.ChangeInstallDir(context.Background(), next, testProducts, false); err != nil {
		t.Fatal(err)
	}
	last := log.made[len(log.made)-1]
	if last.Name != "Yuve Launcher" || last.Dir != next || last.Target != launcherPath(next) || !exists(launcherPath(next)) {
		t.Fatalf("launcher shortcut after move %+v", last)
	}
	_ = os.Remove(launcherPath(next))
	if err := os.MkdirAll(filepath.Join(launcherPath(next), "busy"), 0o755); err != nil { // destination cannot be replaced
		t.Fatal(err)
	}
	if got := placeLauncher(self, next); got != launcherPath(next) {
		t.Fatalf("unwritable destination returned %q", got)
	}
}
