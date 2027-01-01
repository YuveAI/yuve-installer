//go:build !windows

package installer

import (
	"context"
	"errors"
	"os/exec"

	"github.com/YuveAI/yuve-installer/internal/catalog"
)

func hideWindow(cmd *exec.Cmd) {}

func createShortcut(s shortcut) error { return nil }

func removeShortcut(name string) {}

func launch(p catalog.Product, dir, exe string) error {
	return errors.New("launching products is only supported on Windows")
}

func runVersion(ctx context.Context, exe string) (string, error) {
	out, err := exec.CommandContext(ctx, exe, "--version").CombinedOutput()
	return string(out), err
}

func stopProcesses(dir string) {}

func stopExecutable(exe string) {}

func removeFromUserPath(bin string) {}

func windowsPowerShellModules(env []string) []string { return env }

func replaceInUserPath(old, new string) {}

func launchConsole(p catalog.Product, dir, exe string) error {
	return errors.New("launching products is only supported on Windows")
}
