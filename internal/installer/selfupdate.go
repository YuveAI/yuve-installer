package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DefaultLauncherManifest is the published manifest of the launcher itself.
const DefaultLauncherManifest = "https://yuve.dev/installer/manifest.json"

// LauncherManifest describes the published YuveLauncher.exe.
type LauncherManifest struct {
	Version string `json:"version"`
	File    string `json:"file"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// UpdateOutcome is the result of a self-update attempt.
type UpdateOutcome struct {
	Updated bool
	From    string
	To      string
	Exe     string
}

func parseVer(v string) ([]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return nil, false
	}
	out := make([]int, 0, len(parts))
	for _, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// NewerVersion reports whether candidate is strictly newer than current.
func NewerVersion(candidate, current string) bool {
	a, ok1 := parseVer(candidate)
	b, ok2 := parseVer(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < len(a) || i < len(b); i++ {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func allowedUpdateURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme == "https" && u.Host == "yuve.dev" {
		return true
	}
	// Loopback is only for automated tests of the update flow.
	if os.Getenv("YUVE_LAUNCHER_UPDATE_ALLOW_LOCAL") == "1" && (u.Scheme == "http" || u.Scheme == "https") &&
		(u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost") {
		return true
	}
	return false
}

// LauncherManifestURL returns the manifest URL, honouring a test override.
func LauncherManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("YUVE_LAUNCHER_MANIFEST_URL")); v != "" && allowedUpdateURL(v) {
		return v
	}
	return DefaultLauncherManifest
}

func fetchLauncherManifest(ctx context.Context, client *http.Client, manifestURL string) (*LauncherManifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, manifestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("manifest HTTP %d", resp.StatusCode)
	}
	var m LauncherManifest
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return nil, err
	}
	return &m, nil
}

func updateFileURL(manifestURL string, m *LauncherManifest) string {
	file := strings.TrimSpace(m.File)
	if file == "" {
		file = "YuveLauncher.exe"
	}
	if strings.HasPrefix(file, "https://") || strings.HasPrefix(file, "http://") {
		return file
	}
	base := manifestURL
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[:i]
	}
	return base + "/" + file
}

func updatedMarkerPath(dataDir string) string { return filepath.Join(dataDir, "launcher-updated.json") }

type updatedMarker struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// TakeUpdatedNotice returns the version the launcher was updated from, once.
func TakeUpdatedNotice(dataDir, current string) string {
	p := updatedMarkerPath(dataDir)
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	_ = os.Remove(p)
	var mk updatedMarker
	if json.Unmarshal(b, &mk) != nil || mk.To != current {
		return ""
	}
	return mk.From
}

func cleanupOldLauncher(self string) {
	for _, suffix := range []string{".old", ".new"} {
		p := self + suffix
		for i := 0; i < 20; i++ {
			if err := os.Remove(p); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
}

// swapExecutable replaces target with replacement using renames, which Windows
// allows even for a running executable. On failure the original is restored.
func swapExecutable(target, replacement string) error {
	old := target + ".old"
	_ = os.Remove(old)
	if err := os.Rename(target, old); err != nil {
		return fmt.Errorf("cannot move the current launcher aside: %w", err)
	}
	if err := os.Rename(replacement, target); err != nil {
		if rerr := os.Rename(old, target); rerr != nil {
			return fmt.Errorf("cannot place the new launcher: %w (rollback failed: %v)", err, rerr)
		}
		return fmt.Errorf("cannot place the new launcher: %w", err)
	}
	return nil
}

func rollbackExecutable(target string) error {
	old := target + ".old"
	_ = os.Remove(target)
	return os.Rename(old, target)
}

// SelfUpdate checks the launcher manifest and, when a newer version is
// published, downloads it, verifies SHA-256 and swaps the running executable.
// When Updated is true the caller must exit so the relaunched copy can run.
func SelfUpdate(ctx context.Context, client *http.Client, current, dataDir string, logf func(string, ...any)) UpdateOutcome {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	self := runningExe()
	if self == "" || !strings.EqualFold(filepath.Ext(self), ".exe") && os.Getenv("YUVE_LAUNCHER_UPDATE_ANY_EXT") != "1" {
		return UpdateOutcome{}
	}
	cleanupOldLauncher(self)
	if os.Getenv("YUVE_LAUNCHER_NO_SELF_UPDATE") == "1" {
		return UpdateOutcome{}
	}
	manifestURL := LauncherManifestURL()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	m, err := fetchLauncherManifest(cctx, client, manifestURL)
	cancel()
	if err != nil {
		logf("self-update: manifest unavailable: %v", err)
		return UpdateOutcome{}
	}
	if !NewerVersion(m.Version, current) || len(strings.TrimSpace(m.SHA256)) != 64 {
		return UpdateOutcome{}
	}
	fileURL := updateFileURL(manifestURL, m)
	if !allowedUpdateURL(fileURL) {
		logf("self-update: refusing %s", fileURL)
		return UpdateOutcome{}
	}
	// Do not retry a version that failed to start before.
	badPath := filepath.Join(dataDir, "launcher-update-failed")
	if b, err := os.ReadFile(badPath); err == nil && strings.EqualFold(strings.TrimSpace(string(b)), m.SHA256) {
		logf("self-update: %s failed earlier, skipping", m.Version)
		return UpdateOutcome{}
	}
	logf("self-update: %s -> %s", current, m.Version)
	tmp := self + ".new"
	_ = os.Remove(tmp)
	dctx, dcancel := context.WithTimeout(ctx, 5*time.Minute)
	err = downloadPlain(dctx, client, fileURL, tmp, m.Size)
	dcancel()
	if err != nil {
		_ = os.Remove(tmp)
		logf("self-update: download failed: %v", err)
		return UpdateOutcome{}
	}
	sum, err := FileSHA256(tmp)
	if err != nil || !strings.EqualFold(sum, strings.TrimSpace(m.SHA256)) {
		_ = os.Remove(tmp)
		logf("self-update: checksum mismatch")
		return UpdateOutcome{}
	}
	if f, err := os.Open(tmp); err == nil {
		var magic [2]byte
		_, _ = io.ReadFull(f, magic[:])
		f.Close()
		if string(magic[:]) != "MZ" {
			_ = os.Remove(tmp)
			logf("self-update: not a Windows executable")
			return UpdateOutcome{}
		}
	}
	if err := swapExecutable(self, tmp); err != nil {
		_ = os.Remove(tmp)
		logf("self-update: %v", err)
		return UpdateOutcome{}
	}
	_ = os.MkdirAll(dataDir, 0o755)
	mk, _ := json.Marshal(updatedMarker{From: current, To: m.Version})
	_ = os.WriteFile(updatedMarkerPath(dataDir), mk, 0o644)
	if err := startAndProbe(self, os.Args[1:]); err != nil {
		logf("self-update: the new launcher did not start: %v, rolling back", err)
		_ = os.Remove(updatedMarkerPath(dataDir))
		if rerr := rollbackExecutable(self); rerr != nil {
			logf("self-update: rollback failed: %v", rerr)
		}
		_ = os.WriteFile(badPath, []byte(strings.ToLower(m.SHA256)), 0o644)
		return UpdateOutcome{}
	}
	logf("self-update: relaunched %s", m.Version)
	return UpdateOutcome{Updated: true, From: current, To: m.Version, Exe: self}
}

func downloadPlain(ctx context.Context, client *http.Client, url, dest string, size int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, 200<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if size > 0 && n != size {
		return fmt.Errorf("size mismatch: got %d, want %d", n, size)
	}
	return nil
}

// startAndProbe starts the updated launcher and treats an exit with an error
// within the first seconds as a failed update.
func startAndProbe(exe string, args []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return err
		}
		return nil
	case <-time.After(3 * time.Second):
		go func() { <-done }()
		return nil
	}
}
