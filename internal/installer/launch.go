package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/YuveAI/yuve-installer/internal/catalog"
)

// launchEnv layers extra variables over base, replacing earlier values of the same name.
func launchEnv(base []string, extra map[string]string) []string {
	keys := make([]string, 0, len(extra))
	set := map[string]bool{}
	for k, v := range extra {
		if catalog.ValidEnv(k, v) {
			keys = append(keys, k)
			set[strings.ToUpper(k)] = true
		}
	}
	sort.Strings(keys)
	out := make([]string, 0, len(base)+len(keys))
	for _, kv := range base {
		// Windows keeps entries such as "=C:=C:\" whose name starts with "=".
		name := kv
		if i := strings.Index(kv[min(1, len(kv)):], "="); i >= 0 {
			name = kv[:i+1]
		}
		if !set[strings.ToUpper(name)] {
			out = append(out, kv)
		}
	}
	for _, k := range keys {
		out = append(out, k+"="+extra[k])
	}
	return out
}

func withEnv(cmd *exec.Cmd, p catalog.Product) *exec.Cmd {
	if len(p.Env) > 0 {
		cmd.Env = launchEnv(os.Environ(), p.Env)
	}
	return cmd
}

func desktopCommand(p catalog.Product, dir, exe string) *exec.Cmd {
	cmd := exec.Command(exe, p.LaunchArgs...)
	cmd.Dir = dir
	return withEnv(cmd, p)
}

func consoleCommand(p catalog.Product, dir, exe string) *exec.Cmd {
	title := "Yuve Harness"
	if p.ID != "yuve-harness" && catalog.SafeShortcutName(p.Shortcut()) && !strings.ContainsAny(p.Shortcut(), "&%^!()") {
		title = p.Shortcut()
	}
	args := append([]string{"/c", "start", title, "/D", dir, "cmd.exe", "/k", exe}, p.LaunchArgs...)
	return withEnv(exec.Command("cmd.exe", args...), p)
}

// opensInConsole reports whether the product's main executable is a console script.
func opensInConsole(p catalog.Product) bool {
	ext := strings.ToLower(filepath.Ext(p.Executable))
	if ext == ".exe" {
		return false
	}
	return p.Kind == "harness" || ext == ".cmd" || ext == ".bat"
}
