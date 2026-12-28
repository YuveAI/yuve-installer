// Package catalog loads the Yuve product catalog published at
// https://yuve.dev/installer/catalog.json, with a local cache and an embedded fallback.
package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DefaultURL is where the launcher looks for the published catalog.
const DefaultURL = "https://yuve.dev/installer/catalog.json"

const maxCatalogBytes = 1 << 20

// Product describes one installable Yuve utility.
type Product struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Kind            string   `json:"kind"`
	Manifest        string   `json:"manifest"`
	Installer       string   `json:"installer,omitempty"`
	Download        string   `json:"download,omitempty"`
	InstallSubdir   string   `json:"installSubdir"`
	Executable      string   `json:"executable"`
	IconURL         string   `json:"iconUrl,omitempty"`
	LaunchArgs      []string `json:"launchArgs,omitempty"`
	ShortcutName    string   `json:"shortcutName,omitempty"`
	ShortcutIconURL string   `json:"shortcutIconUrl,omitempty"`
	// ConsoleExecutable is an optional command-line entry point opened by the Console button.
	ConsoleExecutable string            `json:"consoleExecutable,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
}

// Notice is an optional message shown above the product list.
type Notice struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
}

// Catalog is the published list of products.
type Catalog struct {
	Schema             int       `json:"schema"`
	MinLauncherVersion string    `json:"minLauncherVersion,omitempty"`
	Notice             *Notice   `json:"notice,omitempty"`
	Products           []Product `json:"products"`
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// Parse decodes and validates a catalog document.
func Parse(data []byte) (*Catalog, error) {
	var c Catalog
	dec := json.NewDecoder(strings.NewReader(string(data)))
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("catalog is not valid JSON: %w", err)
	}
	if c.Schema != 1 {
		return nil, fmt.Errorf("unsupported catalog schema %d", c.Schema)
	}
	if len(c.Products) == 0 {
		return nil, errors.New("catalog has no products")
	}
	seen := map[string]bool{}
	for i, p := range c.Products {
		if !idPattern.MatchString(p.ID) {
			return nil, fmt.Errorf("product %d has an invalid id %q", i, p.ID)
		}
		if seen[p.ID] {
			return nil, fmt.Errorf("duplicate product id %q", p.ID)
		}
		seen[p.ID] = true
		if strings.TrimSpace(p.Name) == "" {
			return nil, fmt.Errorf("product %q has no name", p.ID)
		}
		switch p.Kind {
		case "harness":
			if !strings.HasPrefix(p.Installer, "https://") {
				return nil, fmt.Errorf("product %q needs an https installer URL", p.ID)
			}
		case "desktop":
			if !strings.HasPrefix(p.Download, "https://") {
				return nil, fmt.Errorf("product %q needs an https download URL", p.ID)
			}
		default:
			return nil, fmt.Errorf("product %q has unknown kind %q", p.ID, p.Kind)
		}
		if p.Manifest != "" && !strings.HasPrefix(p.Manifest, "https://") {
			return nil, fmt.Errorf("product %q manifest must use https", p.ID)
		}
		if !safeRelative(p.InstallSubdir) {
			return nil, fmt.Errorf("product %q has an unsafe installSubdir", p.ID)
		}
		if !safeRelative(p.Executable) {
			return nil, fmt.Errorf("product %q has an unsafe executable path", p.ID)
		}
		if p.ConsoleExecutable != "" && !safeRelative(p.ConsoleExecutable) {
			return nil, fmt.Errorf("product %q has an unsafe consoleExecutable path", p.ID)
		}
		if err := validateOptions(&c.Products[i]); err != nil {
			return nil, fmt.Errorf("product %q %w", p.ID, err)
		}
	}
	if c.MinLauncherVersion != "" {
		if _, ok := parseVersion(c.MinLauncherVersion); !ok {
			return nil, fmt.Errorf("invalid minLauncherVersion %q", c.MinLauncherVersion)
		}
	}
	if n := c.Notice; n != nil {
		n.Text = strings.TrimSpace(n.Text)
		if !AllowedURL(n.URL) {
			n.URL = ""
		}
		if n.Text == "" {
			c.Notice = nil
		}
	}
	return &c, nil
}

func safeRelative(p string) bool {
	if p == "" || strings.ContainsAny(p, `:*?"<>|`) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		return false
	}
	for _, part := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." || part == "." {
			return false
		}
	}
	return !filepath.IsAbs(p)
}

// Find returns the product with the given id.
func (c *Catalog) Find(id string) (Product, bool) {
	for _, p := range c.Products {
		if p.ID == id {
			return p, true
		}
	}
	return Product{}, false
}

// Source says where a loaded catalog came from.
type Source string

const (
	SourceRemote   Source = "remote"
	SourceCache    Source = "cache"
	SourceEmbedded Source = "embedded"
)

// Loader fetches the catalog and keeps the last good copy on disk.
type Loader struct {
	URL      string
	CacheDir string
	Embedded []byte
	Client   *http.Client
}

// Load returns the freshest valid catalog available.
func (l *Loader) Load(ctx context.Context) (*Catalog, Source, error) {
	url := l.URL
	if url == "" {
		url = DefaultURL
	}
	client := l.Client
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	remoteErr := error(nil)
	if data, err := fetch(ctx, client, url); err == nil {
		if c, perr := Parse(data); perr == nil {
			l.writeCache(data)
			return c, SourceRemote, nil
		} else {
			remoteErr = perr
		}
	} else {
		remoteErr = err
	}
	if l.CacheDir != "" {
		if data, err := os.ReadFile(filepath.Join(l.CacheDir, "catalog.cache.json")); err == nil {
			if c, perr := Parse(data); perr == nil {
				return c, SourceCache, nil
			}
		}
	}
	if c, err := Parse(l.Embedded); err == nil {
		return c, SourceEmbedded, nil
	}
	return nil, "", fmt.Errorf("no valid catalog available: %v", remoteErr)
}

func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("User-Agent", "YuveLauncher")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog request returned HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes))
}

func (l *Loader) writeCache(data []byte) {
	if l.CacheDir == "" {
		return
	}
	if err := os.MkdirAll(l.CacheDir, 0o755); err != nil {
		return
	}
	tmp := filepath.Join(l.CacheDir, "catalog.cache.json.tmp")
	if os.WriteFile(tmp, data, 0o644) == nil {
		_ = os.Rename(tmp, filepath.Join(l.CacheDir, "catalog.cache.json"))
	}
}
