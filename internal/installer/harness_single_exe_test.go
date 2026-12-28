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
