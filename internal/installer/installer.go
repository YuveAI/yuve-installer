// Package installer performs deterministic install, update, launch and uninstall
// operations for the products listed in the Yuve catalog.
package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

// Stage names shown to the user.
const (
	StageDownloading = "Downloading"
	StageChecking    = "Checking files"
	StageInstalling  = "Installing"
	StageSettingUp   = "Setting up"
	StageRemoving    = "Removing"
)

// Progress is emitted while an operation runs.
type Progress struct {
	ID      string `json:"id"`
	Stage   string `json:"stage"`
	Percent int    `json:"percent"`
	Done    bool   `json:"done"`
	Error   string `json:"error"`

	// Download telemetry, set while Stage is Downloading.
	Downloaded int64   `json:"downloaded,omitempty"`
	Total      int64   `json:"total,omitempty"`
	Speed      float64 `json:"speed,omitempty"` // bytes per second, smoothed
	Detail     string  `json:"detail,omitempty"`
}

// Emit receives progress updates.
type Emit func(Progress)

// Manager runs product operations.
type Manager struct {
	Store  *config.Store
	Client *http.Client

	mu     sync.Mutex
	busy   map[string]bool
	moving bool

	launcherMu sync.Mutex
}

// New creates a manager.
func New(store *config.Store) *Manager {
	return &Manager{
		Store:  store,
		Client: &http.Client{Timeout: 30 * time.Minute},
		busy:   map[string]bool{},
	}
}

// ProductState is the UI view of one product.
type ProductState struct {
	catalog.Product
	Installed        bool   `json:"installed"`
	InstalledVersion string `json:"installedVersion"`
	LatestVersion    string `json:"latestVersion"`
	HasConsole       bool   `json:"hasConsole"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Path             string `json:"path"`
}

func (m *Manager) lock(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.moving {
		return errors.New("wait until the install folder has been moved")
	}
	if m.busy[id] {
		return errors.New("another operation is already running for this product")
	}
	m.busy[id] = true
	return nil
}

func (m *Manager) unlock(id string) {
	m.mu.Lock()
	delete(m.busy, id)
	m.mu.Unlock()
}

func productDir(cfg *config.Config, p catalog.Product) string {
	// The single-file Harness executable sits in the install folder itself, next to the launcher.
	if p.Kind == "harness" {
		return cfg.InstallDir
	}
	return filepath.Join(cfg.InstallDir, filepath.FromSlash(p.InstallSubdir))
}

func legacyHarnessDir(cfg *config.Config, p catalog.Product) string {
	sub := strings.TrimSpace(p.InstallSubdir)
	if sub == "" {
		sub = "harness"
	}
	return filepath.Join(cfg.InstallDir, filepath.FromSlash(sub))
}

func exePath(dir string, p catalog.Product) string {
	return filepath.Join(dir, filepath.FromSlash(p.Executable))
}

// States returns the catalog products annotated with their install state.
func (m *Manager) States(ctx context.Context, cat *catalog.Catalog) ([]ProductState, error) {
	cfg, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	out := make([]ProductState, 0, len(cat.Products))
	for _, p := range cat.Products {
		st := ProductState{Product: p}
		st.HasConsole = p.ConsoleExecutable != ""
		dir := productDir(cfg, p)
		rec, tracked := cfg.Products[p.ID]
		if tracked && exists(resolvedExePath(dir, p)) {
			st.Installed = true
			st.InstalledVersion = rec.Version
			st.Path = dir
		}
		if latest, err := m.latestVersion(ctx, p); err == nil {
			st.LatestVersion = latest
			if st.Installed && latest != "" && rec.Version != "" && latest != rec.Version {
				st.UpdateAvailable = true
			}
		}
		out = append(out, st)
	}
	return out, nil
}

type harnessManifest struct {
	Version string `json:"version"`
}

type desktopManifest struct {
	Version     string `json:"version"`
	VersionFull string `json:"version_full"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
}

func (m *Manager) getJSON(ctx context.Context, url string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := m.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d", url, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

func (m *Manager) latestVersion(ctx context.Context, p catalog.Product) (string, error) {
	if p.Manifest == "" {
		return "", errors.New("no manifest")
	}
	switch p.Kind {
	case "harness":
		var hm harnessManifest
		if err := m.getJSON(ctx, p.Manifest, &hm); err != nil {
			return "", err
		}
		return hm.Version, nil
	default:
		var dm desktopManifest
		if err := m.getJSON(ctx, p.Manifest, &dm); err != nil {
			return "", err
		}
		if dm.VersionFull != "" {
			return dm.VersionFull, nil
		}
		return dm.Version, nil
	}
}

func emit(e Emit, id, stage string, pct int) {
	if e == nil {
		return
	}
	p := Progress{ID: id, Stage: stage, Percent: pct}
	if stage == StageInstalling || stage == StageSettingUp || stage == StageChecking {
		p.Detail = "Extracting & configuring..."
	}
	e(p)
}

func finish(e Emit, id string, err error) error {
	if e != nil {
		p := Progress{ID: id, Stage: "Done", Percent: 100, Done: true}
		if err != nil {
			p.Error = err.Error()
			p.Stage = "Failed"
		}
		e(p)
	}
	return err
}

// Install installs or reinstalls a product into the configured install directory.
func (m *Manager) Install(ctx context.Context, p catalog.Product, e Emit) error {
	if err := m.lock(p.ID); err != nil {
		return finish(e, p.ID, err)
	}
	defer m.unlock(p.ID)
	e = newTracker(e).emit
	var err error
	switch p.Kind {
	case "desktop":
		err = m.installDesktop(ctx, p, e)
	case "harness":
		err = m.installHarness(ctx, p, e)
	default:
		err = fmt.Errorf("unsupported product kind %q", p.Kind)
	}
	return finish(e, p.ID, err)
}

// Update reinstalls the latest version of a product.
func (m *Manager) Update(ctx context.Context, p catalog.Product, e Emit) error {
	return m.Install(ctx, p, e)
}

func (m *Manager) installDesktop(ctx context.Context, p catalog.Product, e Emit) error {
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	emit(e, p.ID, StageDownloading, 2)
	var dm desktopManifest
	if err := m.getJSON(ctx, p.Manifest, &dm); err != nil {
		return fmt.Errorf("could not read the release information: %w", err)
	}
	if len(strings.TrimSpace(dm.SHA256)) != 64 {
		return errors.New("the release information has no SHA-256 checksum")
	}
	url := p.Download
	if url == "" {
		url = dm.URL
	}
	if !strings.HasPrefix(url, "https://") {
		return errors.New("the download URL must use https")
	}
	if err := os.MkdirAll(cfg.InstallDir, 0o755); err != nil {
		return fmt.Errorf("cannot create the install folder: %w", err)
	}
	work, err := os.MkdirTemp(cfg.InstallDir, ".yuve-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	zipPath := filepath.Join(work, "package.zip")
	if err := m.download(ctx, url, zipPath, dm.Size, func(done, total int64) {
		e(Progress{ID: p.ID, Stage: StageDownloading, Percent: downloadPct(done, total), Downloaded: done, Total: total,
			Speed: -1}) // negative speed asks the tracker to compute the smoothed rate
	}); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}

	emit(e, p.ID, StageChecking, 82)
	if err := VerifySHA256(zipPath, dm.SHA256); err != nil {
		return err
	}

	emit(e, p.ID, StageInstalling, 86)
	staged := filepath.Join(work, "unpacked")
	if err := ExtractZip(zipPath, staged); err != nil {
		return fmt.Errorf("could not unpack the download: %w", err)
	}
	root, err := findExecutableRoot(staged, p.Executable)
	if err != nil {
		return err
	}
	dest := productDir(cfg, p)
	if err := SwapDir(root, dest); err != nil {
		return err
	}

	emit(e, p.ID, StageSettingUp, 92)
	exe := exePath(dest, p)
	shortcut, err := m.installShortcut(ctx, cfg, p, dest, exe)
	if err != nil {
		return err
	}
	version := dm.VersionFull
	if version == "" {
		version = dm.Version
	}
	_, err = m.Store.Update(func(c *config.Config) error {
		c.Products[p.ID] = config.Installed{Version: version, Path: dest, SHA256: strings.ToLower(dm.SHA256), Shortcut: shortcut}
		return nil
	})
	emit(e, p.ID, StageSettingUp, 98)
	return err
}

func findExecutableRoot(dir, exe string) (string, error) {
	rel := filepath.FromSlash(exe)
	if exists(filepath.Join(dir, rel)) {
		return dir, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, en := range entries {
		if en.IsDir() && exists(filepath.Join(dir, en.Name(), rel)) {
			return filepath.Join(dir, en.Name()), nil
		}
	}
	return "", fmt.Errorf("the download does not contain %s", exe)
}

// download fetches url into dest. progress receives (bytesDone, totalBytes).
func (m *Manager) download(ctx context.Context, url, dest string, size int64, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	resp, err := m.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > 0 {
		size = resp.ContentLength
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	var done int64
	buf := make([]byte, 256<<10)
	lastEmit := time.Time{}
	if progress != nil {
		progress(0, size)
	}
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				return werr
			}
			done += int64(n)
			if progress != nil && time.Since(lastEmit) >= 100*time.Millisecond {
				lastEmit = time.Now()
				progress(done, size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if progress != nil {
		if size <= 0 || done > size {
			size = done
		}
		progress(done, size)
	}
	return nil
}

func downloadPct(done, total int64) int {
	if total <= 0 {
		return 1
	}
	pct := int(done * downloadEnd / total)
	if pct > downloadEnd {
		pct = downloadEnd
	}
	return pct
}

// LaunchConsole opens the product's command-line entry point in a console window.
func (m *Manager) LaunchConsole(p catalog.Product) error {
	if p.ConsoleExecutable == "" {
		return fmt.Errorf("%s has no console", p.Name)
	}
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	dir := productDir(cfg, p)
	exe := consoleExePath(dir, p)
	if _, ok := cfg.Products[p.ID]; !ok || !exists(exe) {
		return fmt.Errorf("the console of %s is not installed", p.Name)
	}
	return launchConsole(p, dir, exe)
}

// Launch starts an installed product.
func (m *Manager) Launch(p catalog.Product) error {
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	dir := productDir(cfg, p)
	exe := resolvedExePath(dir, p)
	if _, ok := cfg.Products[p.ID]; !ok || !exists(exe) {
		return fmt.Errorf("%s is not installed", p.Name)
	}
	return launch(p, filepath.Dir(exe), exe)
}

// Uninstall removes a product installed by the launcher.
func (m *Manager) Uninstall(ctx context.Context, p catalog.Product, e Emit) error {
	if err := m.lock(p.ID); err != nil {
		return finish(e, p.ID, err)
	}
	defer m.unlock(p.ID)
	err := m.uninstall(ctx, p, e)
	return finish(e, p.ID, err)
}

func (m *Manager) uninstall(ctx context.Context, p catalog.Product, e Emit) error {
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	dir := productDir(cfg, p)
	emit(e, p.ID, StageRemoving, 10)
	switch p.Kind {
	case "desktop":
		stopProcesses(dir)
		deleteShortcut(installedShortcut(cfg.Products[p.ID], p))
	case "harness":
		legacy := legacyHarnessDir(cfg, p)
		stopExecutable(resolvedExePath(dir, p))
		if !samePath(legacy, dir) {
			stopProcesses(legacy)
		}
		if name := installedShortcut(cfg.Products[p.ID], p); name != "" {
			deleteShortcut(name)
		}
		removeFromUserPath(filepath.Join(legacy, "bin"))
		cleanupHarnessHiddenRuntime()
	}
	if p.Kind == "harness" || p.ShortcutIconURL != "" {
		_ = os.Remove(filepath.Join(dir, shortcutIconFile))
		if p.Kind == "harness" {
			_ = os.Remove(filepath.Join(legacyHarnessDir(cfg, p), shortcutIconFile))
		}
	}
	emit(e, p.ID, StageRemoving, 40)
	if p.Kind == "harness" {
		exe := resolvedExePath(dir, p)
		if exists(exe) && samePath(filepath.Dir(exe), dir) {
			stopExecutable(exe)
			if err := os.Remove(exe); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("could not remove %s: %w", exe, err)
			}
		}
		legacy := legacyHarnessDir(cfg, p)
		if !samePath(legacy, dir) && exists(legacy) {
			if err := removeAllRetry(legacy); err != nil {
				return fmt.Errorf("could not remove %s: %w", legacy, err)
			}
		}
	} else if err := removeAllRetry(dir); err != nil {
		return fmt.Errorf("could not remove %s: %w", dir, err)
	}
	emit(e, p.ID, StageRemoving, 90)
	_, err = m.Store.Update(func(c *config.Config) error {
		delete(c.Products, p.ID)
		return nil
	})
	return err
}

// installedShortcut is the shortcut name recorded at install time.
func installedShortcut(rec config.Installed, p catalog.Product) string {
	if catalog.SafeShortcutName(rec.Shortcut) {
		return rec.Shortcut
	}
	if p.Kind == "harness" {
		return "" // earlier Harness installs had no shortcut
	}
	// Records written before shortcut names were stored used the product name.
	if rec.Path != "" && catalog.SafeShortcutName(p.Name) {
		return p.Name
	}
	return p.Shortcut()
}

func removeAllRetry(dir string) error {
	var err error
	for i := 0; i < 20; i++ {
		if err = os.RemoveAll(dir); err == nil && !exists(dir) {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err == nil {
		err = errors.New("files are still in use")
	}
	return err
}

// SetInstallDir stores a new install directory.
func (m *Manager) SetInstallDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", errors.New("choose an absolute folder path")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot use this folder: %w", err)
	}
	cfg, err := m.Store.Update(func(c *config.Config) error {
		c.InstallDir = dir
		return nil
	})
	if err != nil {
		return "", err
	}
	return cfg.InstallDir, nil
}
