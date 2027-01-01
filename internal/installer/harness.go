package installer

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

func (m *Manager) installHarness(ctx context.Context, p catalog.Product, e Emit) error {
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	dest := legacyHarnessDir(cfg, p)
	emit(e, p.ID, StageDownloading, 3)
	if man, ok := m.tryFetchSingleExeManifest(ctx, p.Manifest); ok {
		return m.installHarnessSingleExe(ctx, p, e, cfg, cfg.InstallDir, man)
	}
	if err := os.MkdirAll(cfg.InstallDir, 0o755); err != nil {
		return fmt.Errorf("cannot create the install folder: %w", err)
	}
	work, err := os.MkdirTemp(cfg.InstallDir, ".yuve-download-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	script := filepath.Join(work, "install.ps1")
	if err := m.download(ctx, p.Installer, script, 0, nil); err != nil {
		return fmt.Errorf("could not download the Yuve Harness installer: %w", err)
	}
	head, err := os.ReadFile(script)
	if err != nil {
		return err
	}
	if len(head) < 100 || !strings.Contains(string(head), "YUVE_HOME") {
		return fmt.Errorf("the Yuve Harness installer script looks invalid")
	}

	version, _ := m.latestVersion(ctx, p)

	// Pre-download every release file install.ps1 needs, with real byte
	// progress, then let install.ps1 read them from a loopback mirror. This
	// keeps one stable "Downloading" phase followed by one "Installing" phase.
	releaseURL := ""
	var mirror *releaseMirror
	releaseDir := filepath.Join(work, "release")
	rel, perr := m.planHarnessRelease(ctx, p.Manifest, dest, releaseDir)
	if perr != nil && ctx.Err() == nil {
		// Retry a transient planning failure once before using the script's own download.
		rel, perr = m.planHarnessRelease(ctx, p.Manifest, dest, releaseDir)
	}
	if perr == nil {
		for i := range rel.files {
			if rel.files[i].size <= 0 {
				rel.files[i].size = m.probeSize(ctx, rel.base+"/"+rel.files[i].name)
			}
		}
		var total int64
		known := true
		for _, f := range rel.files {
			if f.size <= 0 {
				known = false
			}
			total += f.size
		}
		var base int64
		ok := true
		for _, f := range rel.files {
			fileBase := base
			var seen int64
			err := m.download(ctx, rel.base+"/"+f.name, filepath.Join(releaseDir, f.name), f.size, func(done, size int64) {
				if size > seen {
					seen = size
				}
				if done > seen {
					seen = done
				}
				t := total
				if !known {
					t = 0
				}
				e(Progress{ID: p.ID, Stage: StageDownloading, Percent: downloadPct(fileBase+done, t), Downloaded: fileBase + done, Total: t, Speed: -1})
			})
			if err != nil {
				// Never serve a partial pre-download from the fallback mirror.
				_ = os.Remove(filepath.Join(releaseDir, f.name))
				ok = false
				break
			}
			if f.size > seen {
				seen = f.size
			}
			base += seen
			if known && base > total {
				total = base
			}
		}
		if ok {
			if known {
				e(Progress{ID: p.ID, Stage: StageDownloading, Percent: downloadEnd, Downloaded: base, Total: total, Speed: -1})
			}
			if mr, merr := startReleaseMirror(releaseDir, rel.base, m.Client); merr == nil {
				mirror = mr
				releaseURL = mr.URL()
			}
		}
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	preloaded := mirror != nil
	var fallback *fallbackProgress
	if mirror == nil {
		// Let install.ps1 download through a counting mirror so the fallback
		// path still reports downloaded bytes, remaining bytes and speed.
		base := releaseBase(p.Manifest)
		if strings.HasPrefix(base, "https://") {
			if _, err := os.Stat(releaseDir); os.IsNotExist(err) {
				_ = os.MkdirAll(releaseDir, 0o755)
			}
			if rel == nil {
				rel = m.fallbackHarnessRelease(ctx, p.Manifest, dest)
			}
			if mr, merr := startReleaseMirror(releaseDir, base, m.Client); merr == nil {
				fallback = newFallbackProgress(p.ID, e, rel)
				mr.fallback.Store(fallback)
				mirror = mr
				releaseURL = mr.URL()
			}
		}
	}
	if mirror != nil {
		defer mirror.Close()
	}
	if fallback != nil {
		defer fallback.close()
	}

	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	cmd.Env = harnessEnv(dest, releaseURL)
	cmd.Env = windowsPowerShellModules(cmd.Env)
	hideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if preloaded {
		emit(e, p.ID, StageInstalling, downloadEnd+2)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start PowerShell: %w", err)
	}
	var tail []string
	var tailMu sync.Mutex
	stop := make(chan struct{})
	var creepMu sync.Mutex
	stopped := false
	if preloaded {
		// Creep forward slowly while install.ps1 unpacks and configures.
		go func() {
			pct := downloadEnd + 2
			tk := time.NewTicker(1500 * time.Millisecond)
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
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		tailMu.Lock()
		tail = append(tail, line)
		if len(tail) > 15 {
			tail = tail[1:]
		}
		tailMu.Unlock()
		if preloaded {
			continue // phases are driven by the launcher, never by script output
		}
		stage, pct := harnessStage(line)
		if stage != "" {
			if fallback != nil {
				fallback.scriptStage(stage, pct)
			} else {
				emit(e, p.ID, stage, pct)
			}
		}
	}
	creepMu.Lock()
	stopped = true
	creepMu.Unlock()
	close(stop)
	waitErr := cmd.Wait()
	if fallback != nil {
		fallback.close()
	}
	if err := waitErr; err != nil {
		return fmt.Errorf("Yuve Harness installation failed: %s", strings.Join(tail, " | "))
	}

	emit(e, p.ID, StageSettingUp, 92)
	exe := resolvedExePath(dest, p)
	if !exists(exe) {
		exe = resolvedExePath(cfg.InstallDir, p)
	}
	if !exists(exe) {
		return fmt.Errorf("Yuve Harness was not found at %s after installation", exe)
	}
	out, err := runVersion(ctx, exe)
	if err != nil {
		return fmt.Errorf("yuve --version failed: %w", err)
	}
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
	return err
}

func harnessEnv(dest, releaseURL string) []string {
	env := os.Environ()
	out := env[:0:0]
	for _, kv := range env {
		k := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		if k == "YUVE_HOME" || k == "YUVE_INSTALL_HOME" || k == "YUVE_RELEASE_URL" {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "YUVE_HOME="+dest)
	if releaseURL != "" {
		out = append(out, "YUVE_RELEASE_URL="+releaseURL)
	}
	return out
}

func harnessStage(line string) (string, int) {
	l := strings.ToLower(line)
	switch {
	case strings.Contains(l, "downloading"):
		return StageDownloading, 25
	case strings.Contains(l, "already up to date"):
		return StageChecking, 40
	case strings.Contains(l, "installing dependencies"):
		return StageInstalling, 65
	case strings.Contains(l, "installing yuve into"):
		return StageDownloading, 15
	case strings.Contains(l, "is installed"):
		return StageSettingUp, 88
	}
	return "", 0
}

func parseVersion(out string) string {
	for _, f := range strings.Fields(out) {
		if len(f) > 0 && f[0] >= '0' && f[0] <= '9' {
			return f
		}
	}
	return strings.TrimSpace(out)
}
