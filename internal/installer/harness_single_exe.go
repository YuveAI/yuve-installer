package installer

// Rebuild marker: launcher 1.1.0 with self-update and faster cold installs.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

type harnessSingleExeManifest struct {
	Version   string `json:"version"`
	Artifacts struct {
		Windows struct {
			File   string `json:"file"`
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"windows"`
		WindowsGUI struct {
			File       string `json:"file"`
			SHA256     string `json:"sha256"`
			Size       int64  `json:"size"`
			Executable string `json:"executable"`
			Format     string `json:"format"`
		} `json:"windows_gui"`
	} `json:"artifacts"`
}

func (m *harnessSingleExeManifest) isSingleExe() bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(m.Artifacts.WindowsGUI.File)), ".exe") &&
		strings.TrimSpace(m.Artifacts.WindowsGUI.SHA256) != ""
}

func harnessLocalRoot() string {
	localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
	if localAppData == "" {
		if home, err := os.UserHomeDir(); err == nil {
			localAppData = filepath.Join(home, "AppData", "Local")
		}
	}
	return filepath.Join(localAppData, "Yuve")
}

func harnessLocalBinDir() string {
	if v := strings.TrimSpace(os.Getenv("YUVE_BIN_DIR")); v != "" {
		return v
	}
	return filepath.Join(harnessLocalRoot(), "bin")
}

func harnessRuntimeDir() string {
	if v := strings.TrimSpace(os.Getenv("YUVE_RUNTIME_ROOT")); v != "" {
		return v
	}
	return filepath.Join(harnessLocalRoot(), "harness-runtime")
}

func harnessExeName(p catalog.Product) string {
	name := filepath.Base(filepath.FromSlash(strings.TrimSpace(p.Executable)))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "Yuve Harness.exe"
	}
	return name
}

func resolvedExePath(dir string, p catalog.Product) string {
	if p.Kind != "harness" {
		return exePath(dir, p)
	}
	legacyName := strings.TrimSpace(p.InstallSubdir)
	if legacyName == "" {
		legacyName = "harness"
	}
	candidates := []string{
		filepath.Join(dir, harnessExeName(p)),
		exePath(dir, p),
		filepath.Join(dir, "gui", "Yuve Harness.exe"),
		filepath.Join(dir, filepath.FromSlash(legacyName), harnessExeName(p)),
		filepath.Join(dir, filepath.FromSlash(legacyName), "gui", "Yuve Harness.exe"),
	}
	if p.Executable != "" {
		candidates = append(candidates, filepath.Join(dir, filepath.FromSlash(legacyName), filepath.FromSlash(p.Executable)))
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		key := strings.ToLower(filepath.Clean(candidate))
		if candidate == "" || seen[key] {
			continue
		}
		seen[key] = true
		if exists(candidate) {
			return candidate
		}
	}
	return filepath.Join(dir, harnessExeName(p))
}

// liftHarnessExecutable removes a Harness executable left in the old harness
// folder after the current executable has been placed in the install folder.
func liftHarnessExecutable(installDir, legacyDir string, p catalog.Product) error {
	if !exists(legacyDir) || samePath(legacyDir, installDir) {
		return nil
	}
	rootExe := filepath.Join(installDir, harnessExeName(p))
	if !exists(rootExe) {
		legacyExe := resolvedExePath(legacyDir, p)
		if exists(legacyExe) {
			stopExecutable(legacyExe)
			if err := replaceFile(legacyExe, rootExe); err != nil {
				return err
			}
		}
	}
	for _, leftover := range []string{
		filepath.Join(legacyDir, harnessExeName(p)),
		filepath.Join(legacyDir, "gui", "Yuve Harness.exe"),
	} {
		if exists(leftover) && !samePath(leftover, rootExe) {
			stopExecutable(leftover)
			_ = os.Remove(leftover)
		}
	}
	entries, err := os.ReadDir(legacyDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(entries) == 0 {
		_ = os.Remove(legacyDir)
	}
	return nil
}

func consoleExePath(dir string, p catalog.Product) string {
	if p.Kind == "harness" {
		globalShim := filepath.Join(harnessLocalBinDir(), "yuve.cmd")
		if exists(globalShim) {
			return globalShim
		}
	}
	return filepath.Join(dir, filepath.FromSlash(p.ConsoleExecutable))
}

// migrateLegacyHarnessDir removes old folder-based Harness files (gui/, install/,
// bin/, shortcut.ico, etc.) inside dest so only Yuve Harness.exe remains.
// The previous launcher installed the 0.2.x runtime with YUVE_HOME=dest, so dest
// can also hold the user's config, memories, sessions and other home data.
// That data is moved into %USERPROFILE%\.yuve, which the single exe uses.
// Existing files in ~/.yuve are kept; a conflicting legacy copy is stored under
// ~/.yuve/legacy-harness-home instead of being deleted. ~/.yuve/gui is removed.
func migrateLegacyHarnessDir(dest string) {
	legacyItems := []string{"gui", "install", "bin", "venv", shortcutIconFile, ".archive.sha256"}
	for _, name := range legacyItems {
		target := filepath.Join(dest, name)
		if exists(target) {
			_ = removeAllRetry(target)
		}
	}
	removeFromUserPath(filepath.Join(dest, "bin"))
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	userHome := filepath.Join(home, ".yuve")
	legacyHomeGUI := filepath.Join(userHome, "gui")
	if exists(legacyHomeGUI) {
		stopProcesses(legacyHomeGUI)
		_ = removeAllRetry(legacyHomeGUI)
	}
	if samePath(dest, userHome) || isInside(dest, userHome) {
		return
	}
	relocateLegacyHarnessHome(dest, userHome)
}

func relocateLegacyHarnessHome(dest, userHome string) {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if strings.EqualFold(name, "Yuve Harness.exe") {
			continue
		}
		if strings.HasPrefix(name, ".work.") || strings.HasPrefix(name, ".yuve-download-") {
			_ = removeAllRetry(filepath.Join(dest, name))
			continue
		}
		if err := os.MkdirAll(userHome, 0o755); err != nil {
			return
		}
		moveLegacyEntry(filepath.Join(dest, name), filepath.Join(userHome, name), userHome, name)
	}
}

func moveLegacyEntry(src, dst, userHome, rel string) {
	srcInfo, err := os.Lstat(src)
	if err != nil {
		return
	}
	dstInfo, err := os.Lstat(dst)
	if os.IsNotExist(err) {
		placeLegacyPath(src, dst)
		return
	}
	if err != nil {
		return
	}
	if srcInfo.IsDir() && dstInfo.IsDir() {
		children, readErr := os.ReadDir(src)
		if readErr != nil {
			return
		}
		for _, c := range children {
			moveLegacyEntry(filepath.Join(src, c.Name()), filepath.Join(dst, c.Name()), userHome, filepath.Join(rel, c.Name()))
		}
		_ = os.Remove(src)
		return
	}
	if !srcInfo.IsDir() && !dstInfo.IsDir() && filesEqual(src, dst) {
		_ = os.Remove(src)
		return
	}
	backup := filepath.Join(userHome, "legacy-harness-home", rel)
	if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
		return
	}
	if exists(backup) {
		backup += ".migrated"
	}
	placeLegacyPath(src, backup)
}

func placeLegacyPath(src, dst string) {
	if err := os.Rename(src, dst); err == nil {
		return
	}
	if err := copyPath(src, dst); err == nil {
		_ = removeAllRetry(src)
	}
}

func copyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := copyPath(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func filesEqual(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil || ai.Size() != bi.Size() {
		return false
	}
	ab, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	bb, err := os.ReadFile(b)
	if err != nil {
		return false
	}
	return string(ab) == string(bb)
}

func cleanupHarnessHiddenRuntime() {
	rt := harnessRuntimeDir()
	if exists(rt) {
		stopProcesses(rt)
		_ = removeAllRetry(rt)
	}
	bin := harnessLocalBinDir()
	for _, name := range []string{"yuve.cmd", "yuve-acp.cmd", "yuve-agent.cmd"} {
		_ = os.Remove(filepath.Join(bin, name))
	}
}

func verifySHA256File(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, strings.TrimSpace(want)) {
		return fmt.Errorf("checksum mismatch for %s", filepath.Base(path))
	}
	return nil
}

func (m *Manager) tryFetchSingleExeManifest(ctx context.Context, manifestURL string) (*harnessSingleExeManifest, bool) {
	if !catalog.AllowedURL(manifestURL) {
		return nil, false
	}
	var man harnessSingleExeManifest
	if err := m.getJSON(ctx, manifestURL, &man); err != nil {
		return nil, false
	}
	if !man.isSingleExe() {
		return nil, false
	}
	return &man, true
}

func (m *Manager) installHarnessSingleExe(ctx context.Context, p catalog.Product, e Emit, cfg *config.Config, dest string, man *harnessSingleExeManifest) error {
	base := releaseBase(p.Manifest)
	if base == "" {
		return fmt.Errorf("invalid manifest URL for %s", p.Name)
	}
	if err := os.MkdirAll(cfg.InstallDir, 0o755); err != nil {
		return fmt.Errorf("cannot create the install folder: %w", err)
	}
	work, err := os.MkdirTemp(cfg.InstallDir, ".yuve-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	started := time.Now()
	logf := func(format string, args ...any) {
		fmt.Printf("[+%5.1fs] %s\n", time.Since(started).Seconds(), fmt.Sprintf(format, args...))
	}
	// Fetch uv and the managed Python while the release files download.
	prefetchCtx, stopPrefetch := context.WithCancel(ctx)
	prefetchDone := make(chan struct{})
	go func() {
		defer close(prefetchDone)
		m.prefetchHarnessToolchain(prefetchCtx, logf)
	}()
	defer func() {
		stopPrefetch()
		<-prefetchDone
	}()

	guiFile := man.Artifacts.WindowsGUI.File
	guiSHA := man.Artifacts.WindowsGUI.SHA256
	guiSize := man.Artifacts.WindowsGUI.Size
	if guiSize <= 0 {
		guiSize = m.probeSize(ctx, base+"/"+guiFile)
	}
	rtFile := man.Artifacts.Windows.File
	rtSHA := man.Artifacts.Windows.SHA256
	rtSize := man.Artifacts.Windows.Size
	if rtFile != "" && rtSize <= 0 {
		rtSize = m.probeSize(ctx, base+"/"+rtFile)
	}
	total := guiSize + rtSize
	known := guiSize > 0 && (rtFile == "" || rtSize > 0)

	guiTmp := filepath.Join(work, guiFile)
	rtTmp := ""
	if rtFile != "" {
		rtTmp = filepath.Join(work, rtFile)
	}
	var progMu sync.Mutex
	var guiDone, rtDone int64
	report := func() {
		t := total
		if !known {
			t = 0
		}
		d := guiDone + rtDone
		e(Progress{ID: p.ID, Stage: StageDownloading, Percent: downloadPct(d, t), Downloaded: d, Total: t, Speed: -1})
	}
	var dlWG sync.WaitGroup
	var guiErr, rtErr error
	dlStart := time.Now()
	dlWG.Add(1)
	go func() {
		defer dlWG.Done()
		guiErr = m.downloadParallel(ctx, base+"/"+guiFile, guiTmp, guiSize, func(done, size int64) {
			progMu.Lock()
			if done > guiDone {
				guiDone = done
			}
			report()
			progMu.Unlock()
		})
	}()
	if rtTmp != "" {
		dlWG.Add(1)
		go func() {
			defer dlWG.Done()
			rtErr = m.downloadParallel(ctx, base+"/"+rtFile, rtTmp, rtSize, func(done, size int64) {
				progMu.Lock()
				if done > rtDone {
					rtDone = done
				}
				report()
				progMu.Unlock()
			})
		}()
	}
	dlWG.Wait()
	if guiErr != nil {
		return fmt.Errorf("could not download Yuve Harness: %w", guiErr)
	}
	if rtErr != nil {
		return fmt.Errorf("could not download Yuve Harness runtime: %w", rtErr)
	}
	logf("timing: download %.1fs (%d bytes)", time.Since(dlStart).Seconds(), guiDone+rtDone)
	if known {
		e(Progress{ID: p.ID, Stage: StageDownloading, Percent: downloadEnd, Downloaded: total, Total: total, Speed: -1})
	}

	emit(e, p.ID, StageChecking, downloadEnd+2)
	checkStart := time.Now()
	if err := verifySHA256File(guiTmp, guiSHA); err != nil {
		return err
	}
	if rtTmp != "" && rtSHA != "" {
		if err := verifySHA256File(rtTmp, rtSHA); err != nil {
			return err
		}
	}

	logf("timing: checksum %.1fs", time.Since(checkStart).Seconds())
	emit(e, p.ID, StageInstalling, downloadEnd+5)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	legacy := legacyHarnessDir(cfg, p)
	stopExecutable(filepath.Join(dest, harnessExeName(p)))
	if !samePath(legacy, dest) {
		stopProcesses(legacy)
		migrateLegacyHarnessDir(legacy)
	}

	exe := filepath.Join(dest, harnessExeName(p))
	if err := replaceFile(guiTmp, exe); err != nil {
		return fmt.Errorf("could not place Yuve Harness.exe: %w", err)
	}
	if err := liftHarnessExecutable(dest, legacy, p); err != nil {
		return fmt.Errorf("could not move Yuve Harness.exe into the install folder: %w", err)
	}

	// Unpack hidden Python runtime into %LOCALAPPDATA%\Yuve\harness-runtime\<ver>
	// and write %LOCALAPPDATA%\Yuve\bin\yuve.cmd on PATH.
	args := []string{"--ensure-runtime", "--release-url", base}
	if rtTmp != "" {
		args = append(args, "--runtime-archive", rtTmp)
		if rtSHA != "" {
			args = append(args, "--runtime-sha256", rtSHA)
		}
	}
	tp := time.Now()
	select {
	case <-prefetchDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	logf("timing: wait for toolchain prefetch %.1fs", time.Since(tp).Seconds())
	rtStart := time.Now()
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not initialize Yuve Harness runtime: %w", err)
	}

	var tail []string
	var tailMu sync.Mutex
	stop := make(chan struct{})
	var creepMu sync.Mutex
	stopped := false
	go func() {
		pct := downloadEnd + 7
		tk := time.NewTicker(1200 * time.Millisecond)
		defer tk.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tk.C:
				if pct < 90 {
					pct++
					creepMu.Lock()
					if !stopped {
						emit(e, p.ID, StageInstalling, pct)
					}
					creepMu.Unlock()
				}
			}
		}
	}()
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		tailMu.Lock()
		tail = append(tail, line)
		if len(tail) > 15 {
			tail = tail[1:]
		}
		tailMu.Unlock()
		logf("runtime: %s", line)
	}
	creepMu.Lock()
	stopped = true
	creepMu.Unlock()
	close(stop)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("Yuve Harness runtime setup failed: %s", strings.Join(tail, " | "))
	}
	logf("timing: runtime init %.1fs", time.Since(rtStart).Seconds())

	emit(e, p.ID, StageSettingUp, 93)
	out, err := runVersion(ctx, exe)
	if err != nil {
		return fmt.Errorf("Yuve Harness --version failed: %w", err)
	}
	version := strings.TrimSpace(man.Version)
	if version == "" {
		version = parseVersion(out)
	}
	shortcut, err := m.installShortcut(ctx, cfg, p, dest, exe)
	if err != nil {
		return err
	}
	_, err = m.Store.Update(func(c *config.Config) error {
		c.Products[p.ID] = config.Installed{Version: version, Path: dest, Shortcut: shortcut}
		return nil
	})
	emit(e, p.ID, StageSettingUp, 98)
	logf("timing: total install %.1fs", time.Since(started).Seconds())
	return err
}

func replaceFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	_ = os.Remove(dst)
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
