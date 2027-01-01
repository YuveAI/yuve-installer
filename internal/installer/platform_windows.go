//go:build windows

package installer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/YuveAI/yuve-installer/internal/catalog"
)

const createNoWindow = 0x08000000

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func startMenuDir() string {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs")
}

func shortcutPath(name string) string {
	return filepath.Join(startMenuDir(), name+".lnk")
}

func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func runHidden(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	hideWindow(cmd)
	return cmd.CombinedOutput()
}

func createShortcut(s shortcut) error {
	lnk := shortcutPath(s.Name)
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	script := fmt.Sprintf("$s = (New-Object -ComObject WScript.Shell).CreateShortcut(%s); $s.TargetPath = %s; $s.Arguments = %s; $s.WorkingDirectory = %s; $s.IconLocation = %s; $s.Description = %s; $s.Save()",
		psQuote(lnk), psQuote(s.Target), psQuote(s.Args), psQuote(s.Dir), psQuote(s.Icon), psQuote(s.Name))
	out, err := runHidden("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	if !exists(lnk) {
		return fmt.Errorf("shortcut %s was not created", lnk)
	}
	return nil
}

func removeShortcut(name string) {
	_ = os.Remove(shortcutPath(name))
}

func launch(p catalog.Product, dir, exe string) error {
	if opensInConsole(p) {
		// Open a new console window with the Yuve command available.
		cmd := consoleCommand(p, dir, exe)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
		return cmd.Start()
	}
	return desktopCommand(p, dir, exe).Start()
}

func runVersion(ctx context.Context, exe string) (string, error) {
	cmd := exec.CommandContext(ctx, "cmd.exe", "/c", exe, "--version")
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func stopProcesses(dir string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	prefix := strings.TrimRight(abs, "\\") + "\\"
	script := fmt.Sprintf("Get-Process | Where-Object { $_.Path -and $_.Path.StartsWith(%s, [System.StringComparison]::OrdinalIgnoreCase) } | Stop-Process -Force -ErrorAction SilentlyContinue", psQuote(prefix))
	_, _ = runHidden("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
}

func stopExecutable(exe string) {
	abs, err := filepath.Abs(exe)
	if err != nil {
		return
	}
	script := fmt.Sprintf("Get-Process | Where-Object { $_.Path -and $_.Path.Equals(%s, [System.StringComparison]::OrdinalIgnoreCase) } | Stop-Process -Force -ErrorAction SilentlyContinue", psQuote(abs))
	_, _ = runHidden("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
}

func removeFromUserPath(bin string) {
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	cur, _, err := key.GetStringValue("Path")
	if err != nil {
		return
	}
	want := strings.TrimRight(bin, "\\")
	var kept []string
	changed := false
	for _, part := range strings.Split(cur, ";") {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(part), "\\"), want) {
			changed = true
			continue
		}
		kept = append(kept, part)
	}
	if changed {
		_ = key.SetStringValue("Path", strings.Join(kept, ";"))
		_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0)
	}
}

// windowsPowerShellModules points PSModulePath at the Windows PowerShell 5.1 modules.
// When the launcher is started from PowerShell 7, the inherited PSModulePath hides
// Windows PowerShell modules such as Get-FileHash, which install.ps1 needs.
func windowsPowerShellModules(env []string) []string {
	systemRoot := os.Getenv("SystemRoot")
	if systemRoot == "" {
		systemRoot = "C:" + string(rune(92)) + "Windows"
	}
	modules := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "Modules")
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.EqualFold(strings.SplitN(kv, "=", 2)[0], "PSModulePath") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PSModulePath="+modules)
}

// replaceInUserPath points an existing user PATH entry at the moved folder.
func replaceInUserPath(old, new string) {
	key, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer key.Close()
	cur, _, err := key.GetStringValue("Path")
	if err != nil {
		return
	}
	want := strings.TrimRight(old, "\\")
	fresh := strings.TrimRight(new, "\\")
	parts := strings.Split(cur, ";")
	hasNew := false
	for _, part := range parts {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(part), "\\"), fresh) {
			hasNew = true
		}
	}
	changed := false
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(part), "\\"), want) {
			changed = true
			if hasNew {
				continue
			}
			out = append(out, new)
			hasNew = true
			continue
		}
		out = append(out, part)
	}
	if changed {
		_ = key.SetStringValue("Path", strings.Join(out, ";"))
		_, _, _ = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW").Call(0)
	}
}

func launchConsole(p catalog.Product, dir, exe string) error {
	cmd := consoleCommand(p, dir, exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	return cmd.Start()
}
