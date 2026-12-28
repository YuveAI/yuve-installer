package catalog

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AllowedURL reports whether raw is an https://yuve.dev/... address.
func AllowedURL(raw string) bool {
	if !strings.HasPrefix(raw, "https://yuve.dev/") || len(raw) == len("https://yuve.dev/") || len(raw) > 2048 {
		return false
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || strings.ContainsRune("\"<>'`{}|^", r) {
			return false
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "yuve.dev" || u.User != nil || u.Opaque != "" {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

var reservedNames = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\..*)?$`)

// SafeShortcutName reports whether name can be used as a Start Menu file name.
func SafeShortcutName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 100 || !utf8.ValidString(name) {
		return false
	}
	if strings.TrimSpace(name) != name || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		// PowerShell also treats typographic quotes as string delimiters.
		if unicode.IsControl(r) || strings.ContainsRune("/\\:*?\"<>|\u2018\u2019\u201a\u201b", r) {
			return false
		}
	}
	return !reservedNames.MatchString(name)
}

// Shortcut returns the Start Menu shortcut name for the product.
func (p Product) Shortcut() string {
	if p.ShortcutName != "" {
		return p.ShortcutName
	}
	return p.Name
}

var consoleArg = regexp.MustCompile(`^[A-Za-z0-9_.,:=/+@-]+$`)

func validateOptions(p *Product) error {
	if !AllowedURL(p.IconURL) {
		p.IconURL = ""
	}
	if !AllowedURL(p.ShortcutIconURL) {
		p.ShortcutIconURL = ""
	}
	if p.ShortcutName != "" && !SafeShortcutName(p.ShortcutName) {
		return errors.New("has an unsafe shortcutName")
	}
	if !SafeShortcutName(p.Shortcut()) {
		return errors.New("has a name that cannot be used for a shortcut")
	}
	ext := strings.ToLower(path.Ext(p.Executable))
	console := p.Kind == "harness" || ext == ".cmd" || ext == ".bat"
	for _, a := range p.LaunchArgs {
		if strings.ContainsRune(a, 0) {
			return errors.New("has an invalid launchArgs entry")
		}
		// These run through cmd.exe, so only plain tokens are accepted.
		if console && !consoleArg.MatchString(a) {
			return fmt.Errorf("has an unsupported launchArgs entry %q", a)
		}
	}
	if p.Env != nil {
		env := map[string]string{}
		for k, v := range p.Env {
			if ValidEnv(k, v) {
				env[k] = v
			}
		}
		p.Env = env
	}
	return nil
}

// ValidEnv reports whether an environment variable can be passed to a process.
func ValidEnv(k, v string) bool {
	return strings.TrimSpace(k) != "" && !strings.ContainsAny(k, "=\x00") && !strings.ContainsRune(v, 0)
}

func parseVersion(v string) ([]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	v, _, _ = strings.Cut(v, "+")
	v, _, _ = strings.Cut(v, "-")
	parts := strings.Split(v, ".")
	if len(parts) > 4 {
		return nil, false
	}
	out := make([]int, 0, len(parts))
	for _, s := range parts {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || strings.HasPrefix(s, "+") {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// NeedsNewerLauncher reports whether current is older than MinLauncherVersion.
func (c *Catalog) NeedsNewerLauncher(current string) bool {
	if c.MinLauncherVersion == "" {
		return false
	}
	want, ok1 := parseVersion(c.MinLauncherVersion)
	have, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < max(len(want), len(have)); i++ {
		var w, h int
		if i < len(want) {
			w = want[i]
		}
		if i < len(have) {
			h = have[i]
		}
		if w != h {
			return h < w
		}
	}
	return false
}
