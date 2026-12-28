// Package config persists the launcher settings in %APPDATA%\Yuve\launcher.json.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Installed records one product installed by the launcher.
type Installed struct {
	Version  string `json:"version"`
	Path     string `json:"path"`
	SHA256   string `json:"sha256,omitempty"`
	Shortcut string `json:"shortcut,omitempty"`
}

// Config is the persisted launcher state.
type Config struct {
	InstallDir string               `json:"installDir"`
	Products   map[string]Installed `json:"products"`
}

// Store reads and writes the launcher configuration.
type Store struct {
	mu   sync.Mutex
	dir  string
	path string
}

// Dir returns the per-user launcher data directory (%APPDATA%\Yuve on Windows).
// YUVE_LAUNCHER_DATA overrides it, which is useful for tests.
func Dir() (string, error) {
	if v := os.Getenv("YUVE_LAUNCHER_DATA"); v != "" {
		return v, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Yuve"), nil
}

// DefaultInstallDir returns %LOCALAPPDATA%\Yuve (or the platform equivalent).
func DefaultInstallDir() string {
	if v := os.Getenv("LOCALAPPDATA"); v != "" {
		return filepath.Join(v, "Yuve")
	}
	if v, err := os.UserCacheDir(); err == nil {
		return filepath.Join(v, "Yuve")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Yuve")
}

// Open returns a store rooted at dir.
func Open(dir string) *Store {
	return &Store{dir: dir, path: filepath.Join(dir, "launcher.json")}
}

// Path returns the configuration file path.
func (s *Store) Path() string { return s.path }

// Dir returns the data directory.
func (s *Store) DataDir() string { return s.dir }

// Load reads the configuration, returning defaults when the file does not exist.
func (s *Store) Load() (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (*Config, error) {
	cfg := &Config{InstallDir: DefaultInstallDir(), Products: map[string]Installed{}}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	var stored Config
	if err := json.Unmarshal(data, &stored); err != nil {
		// A corrupt file must not brick the launcher; fall back to defaults.
		return cfg, nil
	}
	if stored.InstallDir != "" {
		cfg.InstallDir = stored.InstallDir
	}
	if stored.Products != nil {
		cfg.Products = stored.Products
	}
	return cfg, nil
}

// Save writes the configuration atomically.
func (s *Store) Save(cfg *Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(cfg)
}

func (s *Store) save(cfg *Config) error {
	if cfg.Products == nil {
		cfg.Products = map[string]Installed{}
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "launcher-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := replaceFile(name, s.path); err != nil {
		os.Remove(name)
		return err
	}
	return nil
}

// Update loads, mutates and saves the configuration under the store lock.
func (s *Store) Update(fn func(*Config) error) (*Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.load()
	if err != nil {
		return nil, err
	}
	if err := fn(cfg); err != nil {
		return nil, err
	}
	if err := s.save(cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}
