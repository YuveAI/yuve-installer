package config

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestDefaultsWhenMissing(t *testing.T) {
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "Local"))
	s := Open(filepath.Join(t.TempDir(), "Yuve"))
	cfg, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(cfg.InstallDir) != "Yuve" || cfg.Products == nil {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestPersistence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Yuve")
	s := Open(dir)
	install := filepath.Join(t.TempDir(), "Apps", "Yuve")
	_, err := s.Update(func(c *Config) error {
		c.InstallDir = install
		c.Products["yuve-desktop"] = Installed{Version: "1.0.4+7", Path: filepath.Join(install, "desktop"), SHA256: "abc"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite again to exercise replacement of an existing file.
	_, err = s.Update(func(c *Config) error {
		c.Products["yuve-harness"] = Installed{Version: "0.1.0", Path: filepath.Join(install, "harness")}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Open(dir).Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InstallDir != install || len(cfg.Products) != 2 || cfg.Products["yuve-desktop"].Version != "1.0.4+7" {
		t.Fatalf("not persisted: %+v", cfg)
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestCorruptFileFallsBack(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "launcher.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Open(dir).Load()
	if err != nil || cfg.InstallDir == "" {
		t.Fatalf("corrupt config should fall back to defaults: %v %+v", err, cfg)
	}
}

func TestConcurrentUpdates(t *testing.T) {
	s := Open(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = s.Update(func(c *Config) error { return nil })
			_, _ = s.Load()
		}()
	}
	wg.Wait()
}
