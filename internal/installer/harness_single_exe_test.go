package installer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/catalog"
)

func TestMigrateLegacyHarnessDirLeavesSingleExeOnly(t *testing.T) {
	dest := t.TempDir()
	for _, rel := range []string{"gui/Yuve Harness.exe", "bin/yuve.cmd", "install/app/x.py", "shortcut.ico", ".archive.sha256"} {
		p := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	migrateLegacyHarnessDir(dest)
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty dest after legacy migration, got %d entries", len(entries))
	}
}

func TestResolvedExePathAndConsoleExePath(t *testing.T) {
	dest := t.TempDir()
	p := catalog.Product{ID: "yuve-harness", Kind: "harness", Executable: "Yuve Harness.exe", ConsoleExecutable: "bin/yuve.cmd"}
	legacy := filepath.Join(dest, "gui", "Yuve Harness.exe")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolvedExePath(dest, p); got != legacy {
		t.Fatalf("expected legacy path %s, got %s", legacy, got)
	}
	install := t.TempDir()
	nested := filepath.Join(install, "harness", "Yuve Harness.exe")
	if err := os.MkdirAll(filepath.Dir(nested), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nested, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	p.InstallSubdir = "harness"
	if got := resolvedExePath(install, p); got != nested {
		t.Fatalf("expected nested harness exe %s, got %s", nested, got)
	}
	rootExe := filepath.Join(install, "Yuve Harness.exe")
	if err := os.WriteFile(rootExe, []byte("MZ-new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolvedExePath(install, p); got != rootExe {
		t.Fatalf("expected root harness exe %s, got %s", rootExe, got)
	}
	if err := liftHarnessExecutable(install, filepath.Join(install, "harness"), p); err != nil {
		t.Fatal(err)
	}
	if exists(nested) || exists(filepath.Join(install, "harness")) {
		t.Fatal("legacy harness folder was left behind")
	}
	got, err := os.ReadFile(rootExe)
	if err != nil || string(got) != "MZ-new" {
		t.Fatalf("root executable changed: %q %v", got, err)
	}
	binDir := t.TempDir()
	t.Setenv("YUVE_BIN_DIR", binDir)
	globalShim := filepath.Join(binDir, "yuve.cmd")
	if err := os.WriteFile(globalShim, []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := consoleExePath(dest, p); got != globalShim {
		t.Fatalf("expected global shim %s, got %s", globalShim, got)
	}
}

func TestMigrateMovesLegacyHomeDataIntoUserHome(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "user")
	dest := filepath.Join(root, "harness")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	userHome := filepath.Join(home, ".yuve")
	for _, rel := range []string{
		"gui/Yuve Harness.exe",
		"install/app/x.py",
		"bin/yuve.cmd",
		"memories/legacy-marker.txt",
		"sessions/old.json",
		"config.yaml",
		".env",
		"Yuve Harness.exe",
	} {
		p := filepath.Join(dest, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("legacy-"+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(userHome, "memories"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userHome, "MEMORY.md"), []byte("keep-user-memory-intact"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userHome, "config.yaml"), []byte("existing-config"), 0o644); err != nil {
		t.Fatal(err)
	}
	migrateLegacyHarnessDir(dest)
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Yuve Harness.exe" {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected only Yuve Harness.exe, got %v", names)
	}
	got, err := os.ReadFile(filepath.Join(userHome, "memories", "legacy-marker.txt"))
	if err != nil || string(got) != "legacy-memories/legacy-marker.txt" {
		t.Fatalf("legacy memory was not moved: %q %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(userHome, "MEMORY.md"))
	if err != nil || string(got) != "keep-user-memory-intact" {
		t.Fatalf("existing memory changed: %q %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(userHome, "config.yaml"))
	if err != nil || string(got) != "existing-config" {
		t.Fatalf("existing config overwritten: %q %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(userHome, "legacy-harness-home", "config.yaml"))
	if err != nil || string(got) != "legacy-config.yaml" {
		t.Fatalf("conflicting legacy config was not preserved: %q %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(userHome, ".env"))
	if err != nil || string(got) != "legacy-.env" {
		t.Fatalf("legacy .env was not moved: %q %v", got, err)
	}
}
