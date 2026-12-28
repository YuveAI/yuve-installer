package installer

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LauncherShortcutName is the Start Menu entry of the launcher itself.
const LauncherShortcutName = "Yuve Launcher"

const launcherExeName = "YuveLauncher.exe"

func launcherPath(installDir string) string {
	return filepath.Join(installDir, launcherExeName)
}

func sameContent(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	if err1 != nil || err2 != nil || sa.Size() != sb.Size() {
		return false
	}
	ha, err1 := FileSHA256(a)
	hb, err2 := FileSHA256(b)
	return err1 == nil && err2 == nil && ha == hb
}

func copyFileTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// placeLauncher copies the launcher at source to <installDir>/YuveLauncher.exe and returns
// the executable the Start Menu shortcut should open. Failures never propagate:
// when the destination is locked by another running instance, the existing copy is kept.
func placeLauncher(source, installDir string) string {
	dest := launcherPath(installDir)
	if source == "" || installDir == "" {
		return dest
	}
	if samePath(source, dest) || sameContent(source, dest) {
		return dest
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		if exists(dest) {
			return dest
		}
		return source
	}
	tmp := dest + ".new"
	if err := copyFileTo(source, tmp); err != nil {
		_ = os.Remove(tmp)
		if exists(dest) {
			return dest
		}
		return source
	}
	if err := os.Rename(tmp, dest); err != nil {
		// Windows refuses to replace a running executable; replace it only when it is not running.
		if rerr := os.Remove(dest); rerr == nil {
			err = os.Rename(tmp, dest)
		}
		if err != nil {
			_ = os.Remove(tmp)
			if exists(dest) {
				return dest
			}
			return source
		}
	}
	return dest
}

func launcherShortcut(target string) shortcut {
	return shortcut{Name: LauncherShortcutName, Target: target, Dir: filepath.Dir(target), Icon: target + ",0"}
}

func runningExe() string {
	self, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(self); err == nil {
		self = resolved
	}
	return self
}

// EnsureLauncherShortcut puts a stable copy of the launcher into the install folder
// and registers "Yuve Launcher" in the Start Menu.
func (m *Manager) EnsureLauncherShortcut() {
	self := runningExe()
	if !strings.EqualFold(filepath.Ext(self), ".exe") {
		return
	}
	cfg, err := m.Store.Load()
	if err != nil {
		return
	}
	m.launcherMu.Lock()
	defer m.launcherMu.Unlock()
	target := placeLauncher(self, cfg.InstallDir)
	_ = writeShortcut(launcherShortcut(target))
}

// relocateLauncher keeps the Start Menu entry of the launcher pointing into the install folder.
// The running executable may be locked, so the old copy is only removed when possible.
func relocateLauncher(m *Manager, oldDir, newDir string) {
	m.launcherMu.Lock()
	defer m.launcherMu.Unlock()
	self := runningExe()
	source := self
	old := launcherPath(oldDir)
	if !strings.EqualFold(filepath.Ext(source), ".exe") || !exists(source) {
		if !exists(old) {
			return
		}
		source = old
	}
	target := placeLauncher(source, newDir)
	if !exists(target) && exists(old) && !samePath(old, source) {
		target = placeLauncher(old, newDir)
	}
	_ = writeShortcut(launcherShortcut(target))
	if !samePath(old, target) && !samePath(old, self) {
		_ = os.Remove(old)
	}
}
