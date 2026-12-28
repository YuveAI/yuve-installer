package installer

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

const (
	shortcutIconFile = "shortcut.ico"
	maxIconBytes     = 2 << 20
)

// shortcut describes one Start Menu entry.
type shortcut struct {
	Name, Target, Args, Dir, Icon string
}

var (
	writeShortcut  = createShortcut
	deleteShortcut = removeShortcut
)

func validICO(b []byte) bool {
	if len(b) < 6 || len(b) > maxIconBytes || !bytes.HasPrefix(b, []byte{0, 0, 1, 0}) {
		return false
	}
	n := int(binary.LittleEndian.Uint16(b[4:6]))
	if n == 0 || len(b) < 6+16*n {
		return false
	}
	for i := 0; i < n; i++ {
		e := b[6+16*i:]
		size, off := uint64(binary.LittleEndian.Uint32(e[8:])), uint64(binary.LittleEndian.Uint32(e[12:]))
		if size == 0 || off < uint64(6+16*n) || off+size > uint64(len(b)) {
			return false
		}
	}
	return true
}

func (m *Manager) fetchIcon(ctx context.Context, url string) ([]byte, error) {
	if !catalog.AllowedURL(url) {
		return nil, errors.New("icon address is not allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	client := *m.Client
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || !catalog.AllowedURL(r.URL.String()) {
			return errors.New("icon redirect is not allowed")
		}
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxIconBytes+1))
	if err != nil {
		return nil, err
	}
	if !validICO(b) {
		return nil, errors.New("not a valid ICO file")
	}
	return b, nil
}

// shortcutIcon returns the IconLocation for a product, falling back to its executable.
func (m *Manager) shortcutIcon(ctx context.Context, p catalog.Product, dir, exe string) string {
	path := filepath.Join(dir, shortcutIconFile)
	if p.ShortcutIconURL != "" {
		if b, err := m.fetchIcon(ctx, p.ShortcutIconURL); err == nil {
			if err := os.WriteFile(path, b, 0o644); err == nil {
				return path + ",0"
			}
		}
	}
	return exe + ",0"
}

func shortcutFor(p catalog.Product, dir, exe, icon string) shortcut {
	s := shortcut{Name: p.Shortcut(), Target: exe, Dir: dir, Icon: icon}
	if p.Kind == "harness" {
		// Keep the console open after the command finishes, as Open does.
		s.Target = filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
		s.Args = strings.Join(append([]string{"/k", `""` + exe + `"`}, p.LaunchArgs...), " ") + `"`
	}
	return s
}

// installShortcut creates the product's Start Menu shortcut and returns its name.
func (m *Manager) installShortcut(ctx context.Context, cfg *config.Config, p catalog.Product, dir, exe string) (string, error) {
	name := p.Shortcut()
	if !catalog.SafeShortcutName(name) {
		return "", fmt.Errorf("unsafe shortcut name %q", name)
	}
	icon := m.shortcutIcon(ctx, p, dir, exe)
	if err := writeShortcut(shortcutFor(p, dir, exe, icon)); err != nil {
		return "", fmt.Errorf("could not create the Start Menu shortcut: %w", err)
	}
	if old, ok := cfg.Products[p.ID]; ok {
		if prev := installedShortcut(old, p); prev != "" && !strings.EqualFold(prev, name) {
			deleteShortcut(prev)
		}
	}
	return name, nil
}
