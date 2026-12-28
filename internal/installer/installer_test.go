package installer

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSHA256Verification(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	if err := os.WriteFile(p, []byte("yuve"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("yuve"))
	want := hex.EncodeToString(sum[:])
	got, err := FileSHA256(p)
	if err != nil || got != want {
		t.Fatalf("got %s want %s (%v)", got, want, err)
	}
	if err := VerifySHA256(p, want); err != nil {
		t.Fatal(err)
	}
	if err := VerifySHA256(p, "0000000000000000000000000000000000000000000000000000000000000000"); err == nil {
		t.Fatal("expected mismatch error")
	}
	if err := VerifySHA256(p, "short"); err == nil {
		t.Fatal("expected invalid digest error")
	}
}

func TestExtractZip(t *testing.T) {
	dir := t.TempDir()
	z := filepath.Join(dir, "a.zip")
	writeZip(t, z, map[string]string{"Yuve.exe": "exe", "data/app.so": "so", "data/flutter_assets/x": "x"})
	dest := filepath.Join(dir, "out")
	if err := ExtractZip(z, dest); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Yuve.exe", "data/app.so", "data/flutter_assets/x"} {
		if !exists(filepath.Join(dest, filepath.FromSlash(f))) {
			t.Fatalf("missing %s", f)
		}
	}
}

func TestExtractZipRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"../evil.txt", "a/../../evil.txt", "/abs.txt"} {
		z := filepath.Join(dir, "bad.zip")
		writeZip(t, z, map[string]string{name: "x"})
		if err := ExtractZip(z, filepath.Join(dir, "out")); err == nil {
			t.Fatalf("entry %q should be rejected", name)
		}
	}
	if exists(filepath.Join(dir, "evil.txt")) {
		t.Fatal("traversal wrote outside the destination")
	}
}

func TestSwapDir(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "desktop")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dest, "old.txt"), []byte("old"), 0o644)
	staged := filepath.Join(dir, "staged")
	_ = os.MkdirAll(staged, 0o755)
	_ = os.WriteFile(filepath.Join(staged, "new.txt"), []byte("new"), 0o644)
	if err := SwapDir(staged, dest); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(dest, "new.txt")) || exists(filepath.Join(dest, "old.txt")) {
		t.Fatal("swap did not replace the directory")
	}
	olds, _ := filepath.Glob(dest + ".old-*")
	if len(olds) != 0 {
		t.Fatalf("backup left behind: %v", olds)
	}
}

func TestDesktopInstallVerifiesAndUninstalls(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "Yuve-Windows.zip")
	writeZip(t, zipPath, map[string]string{"Yuve.exe": "binary", "data/app.so": "so"})
	sum, _ := FileSHA256(zipPath)
	zipBytes, _ := os.ReadFile(zipPath)

	corrupt := false
	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/latest.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.0.4", "version_full": "1.0.4+7", "url": base + "/Yuve-Windows.zip", "sha256": sum, "size": len(zipBytes)})
	})
	mux.HandleFunc("/Yuve-Windows.zip", func(w http.ResponseWriter, r *http.Request) {
		if corrupt {
			_, _ = w.Write([]byte("tampered"))
			return
		}
		_, _ = w.Write(zipBytes)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()
	base = srv.URL

	store := config.Open(filepath.Join(dir, "data"))
	installDir := filepath.Join(dir, "install")
	if _, err := New(store).SetInstallDir(installDir); err != nil {
		t.Fatal(err)
	}
	m := New(store)
	m.Client = srv.Client()
	p := catalog.Product{ID: "yuve-desktop", Name: "Yuve Desktop", Kind: "desktop", Manifest: base + "/latest.json", Download: base + "/Yuve-Windows.zip", InstallSubdir: "desktop", Executable: "Yuve.exe"}

	var stages []string
	err := m.Install(context.Background(), p, func(pr Progress) {
		if len(stages) == 0 || stages[len(stages)-1] != pr.Stage {
			stages = append(stages, pr.Stage)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(installDir, "desktop", "Yuve.exe")) {
		t.Fatal("Yuve.exe not installed")
	}
	cfg, _ := store.Load()
	if cfg.Products["yuve-desktop"].Version != "1.0.4+7" || cfg.Products["yuve-desktop"].SHA256 != sum {
		t.Fatalf("install not recorded: %+v", cfg.Products)
	}
	for _, want := range []string{StageDownloading, StageChecking, StageInstalling, StageSettingUp, "Done"} {
		found := false
		for _, s := range stages {
			found = found || s == want
		}
		if !found {
			t.Fatalf("stage %q missing from %v", want, stages)
		}
	}

	// A tampered download must be rejected and keep the installed version.
	corrupt = true
	if err := m.Install(context.Background(), p, nil); err == nil {
		t.Fatal("tampered download was accepted")
	}
	if !exists(filepath.Join(installDir, "desktop", "Yuve.exe")) {
		t.Fatal("failed update removed the installed version")
	}

	if err := m.Uninstall(context.Background(), p, nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(installDir, "desktop")) {
		t.Fatal("desktop directory still exists after uninstall")
	}
	cfg, _ = store.Load()
	if _, ok := cfg.Products["yuve-desktop"]; ok {
		t.Fatal("uninstall did not clear the config record")
	}
}
