package installer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
)

// harnessRelease describes the Windows files that install.ps1 fetches from
// $YUVE_RELEASE_URL (https://yuve.dev/releases/latest by default).
type harnessRelease struct {
	base    string // upstream release directory URL
	archive string
	gui     string
	files   []releaseFile
}

type releaseFile struct {
	name string
	size int64
}

type harnessReleaseManifest struct {
	Artifacts struct {
		Windows struct {
			File   string `json:"file"`
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"windows"`
		GUI struct {
			File   string `json:"file"`
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"windows_gui"`
	} `json:"artifacts"`
}

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

func releaseBase(manifestURL string) string {
	u := strings.TrimSuffix(strings.TrimSpace(manifestURL), "/")
	return strings.TrimSuffix(u, "/manifest.json")
}

func readStamp(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(string(b)))
}

// planHarnessRelease downloads manifest.json and SHA256SUMS into dir and lists
// the large artifacts install.ps1 will need for the installation in dest.
func (m *Manager) planHarnessRelease(ctx context.Context, manifestURL, dest, dir string) (*harnessRelease, error) {
	base := releaseBase(manifestURL)
	if !strings.HasPrefix(base, "https://") {
		return nil, fmt.Errorf("the release URL must use https")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	rel := &harnessRelease{base: base}
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := m.download(ctx, base+"/manifest.json", manifestPath, 0, nil); err != nil {
		return nil, fmt.Errorf("could not read the release manifest: %w", err)
	}
	if err := m.download(ctx, base+"/SHA256SUMS", filepath.Join(dir, "SHA256SUMS"), 0, nil); err != nil {
		return nil, fmt.Errorf("could not read the release checksums: %w", err)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, err
	}
	var hm harnessReleaseManifest
	if err := json.Unmarshal(raw, &hm); err != nil {
		return nil, fmt.Errorf("the release manifest is invalid: %w", err)
	}

	// Same selection as install.ps1: the yuve-*-windows.zip line of SHA256SUMS.
	sums, _ := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	archiveSHA := ""
	var fallback string
	var fallbackSHA string
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		name := f[1]
		if strings.HasPrefix(name, "yuve-") && strings.HasSuffix(name, "-windows.zip") {
			rel.archive, archiveSHA = name, strings.ToLower(f[0])
			break
		}
		if fallback == "" && strings.HasSuffix(name, ".zip") && !strings.Contains(name, "Desktop") {
			fallback, fallbackSHA = name, strings.ToLower(f[0])
		}
	}
	if rel.archive == "" {
		rel.archive, archiveSHA = fallback, fallbackSHA
	}
	if rel.archive == "" && hm.Artifacts.Windows.File != "" {
		rel.archive, archiveSHA = hm.Artifacts.Windows.File, strings.ToLower(hm.Artifacts.Windows.SHA256)
	}
	if rel.archive != "" && !safeName.MatchString(rel.archive) {
		return nil, fmt.Errorf("invalid archive name in the release checksums")
	}

	root := filepath.Join(dest, "install")
	needArchive := rel.archive != "" && !(archiveSHA != "" &&
		readStamp(filepath.Join(root, "archive.sha256")) == archiveSHA &&
		exists(filepath.Join(root, "app", "yuve-release.json")))
	if needArchive {
		size := hm.Artifacts.Windows.Size
		if hm.Artifacts.Windows.File != rel.archive {
			size = 0
		}
		rel.files = append(rel.files, releaseFile{name: rel.archive, size: size})
	}

	if g := hm.Artifacts.GUI; g.File != "" && g.SHA256 != "" {
		if !safeName.MatchString(g.File) {
			return nil, fmt.Errorf("invalid GUI archive name in manifest.json")
		}
		rel.gui = g.File
		guiDir := filepath.Join(dest, "gui")
		current := readStamp(filepath.Join(guiDir, ".archive.sha256")) == strings.ToLower(g.SHA256) &&
			exists(filepath.Join(guiDir, "Yuve Harness.exe"))
		if !current {
			rel.files = append(rel.files, releaseFile{name: g.File, size: g.Size})
		}
	}
	return rel, nil
}

// releaseMirror serves pre-downloaded release files on 127.0.0.1 and proxies
// any other path to the upstream release directory.
type releaseMirror struct {
	dir      string
	upstream string
	client   *http.Client
	srv      *http.Server
	ln       net.Listener
	fallback atomic.Pointer[fallbackProgress]
}

func startReleaseMirror(dir, upstream string, client *http.Client) (*releaseMirror, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	rm := &releaseMirror{dir: dir, upstream: strings.TrimSuffix(upstream, "/"), client: client, ln: ln}
	rm.srv = &http.Server{Handler: rm}
	go rm.srv.Serve(ln)
	return rm, nil
}

func (rm *releaseMirror) URL() string {
	return "http://" + rm.ln.Addr().String()
}

func (rm *releaseMirror) Close() {
	if rm != nil && rm.srv != nil {
		rm.srv.Close()
	}
}

func (rm *releaseMirror) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := path.Base(path.Clean(r.URL.Path))
	if safeName.MatchString(name) {
		local := filepath.Join(rm.dir, name)
		if st, err := os.Stat(local); err == nil && !st.IsDir() {
			w.Header().Set("Content-Type", "application/octet-stream")
			if f := rm.fallback.Load(); f != nil && r.Method == http.MethodGet && trackedArchive(name) {
				f.begin(name, st.Size())
				file, err := os.Open(local)
				if err != nil {
					http.Error(w, "cached release file unavailable", http.StatusInternalServerError)
					return
				}
				defer file.Close()
				w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
				fw := &fallbackWriter{w: w, f: f, name: name}
				n, err := io.Copy(fw, file)
				f.end(name, n, err)
				return
			}
			http.ServeFile(w, r, local)
			return
		}
	}
	// Safety fallback: anything not pre-downloaded comes from the real release.
	req, err := http.NewRequestWithContext(r.Context(), r.Method, rm.upstream+"/"+name, nil)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	resp, err := rm.client.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Type", "Content-Length", "Accept-Ranges", "Content-Range"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		if f := rm.fallback.Load(); f != nil && trackedArchive(name) && resp.StatusCode == http.StatusOK {
			f.begin(name, resp.ContentLength)
			n, err := io.Copy(&fallbackWriter{w: w, f: f, name: name}, resp.Body)
			f.end(name, n, err)
			return
		}
		io.Copy(w, resp.Body)
	}
}
