package installer

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type fallbackFile struct {
	done     int64
	size     int64
	complete bool
}

// fallbackProgress reports bytes when install.ps1 downloads the release itself
// through the loopback mirror after pre-downloading failed.
type fallbackProgress struct {
	mu       sync.Mutex
	id       string
	emit     Emit
	files    map[string]*fallbackFile
	last     time.Time
	closed   bool
	pending  string
	pendingP int
}

func newFallbackProgress(id string, e Emit, rel *harnessRelease) *fallbackProgress {
	f := &fallbackProgress{id: id, emit: e, files: map[string]*fallbackFile{}}
	if rel != nil {
		for _, file := range rel.files {
			f.files[file.name] = &fallbackFile{size: file.size}
		}
	}
	return f
}

func trackedArchive(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".zip")
}

func (f *fallbackProgress) report(force bool) {
	if f.closed || f.emit == nil {
		return
	}
	now := time.Now()
	if !force && now.Sub(f.last) < 100*time.Millisecond {
		return
	}
	f.last = now
	var done, total int64
	known := true
	for _, file := range f.files {
		done += file.done
		if file.size <= 0 {
			known = false
		}
		total += file.size
	}
	if !known {
		total = 0
	}
	f.emit(Progress{ID: f.id, Stage: StageDownloading, Percent: downloadPct(done, total), Downloaded: done, Total: total, Speed: -1})
}

func (f *fallbackProgress) allComplete() bool {
	if len(f.files) == 0 {
		return false
	}
	for _, file := range f.files {
		if !file.complete {
			return false
		}
	}
	return true
}

// scriptStage keeps the fallback in Downloading while the script still has
// release archives to fetch (the GUI archive is requested after the CLI setup).
func (f *fallbackProgress) scriptStage(stage string, pct int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	if stage == StageDownloading {
		return // byte progress drives this phase
	}
	if len(f.files) > 0 && !f.allComplete() {
		f.pending, f.pendingP = stage, pct
		return
	}
	emit(f.emit, f.id, stage, pct)
}

func (f *fallbackProgress) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

type fallbackWriter struct {
	w    io.Writer
	f    *fallbackProgress
	name string
	done int64
}

func (w *fallbackWriter) Write(b []byte) (int, error) {
	n, err := w.w.Write(b)
	if n > 0 {
		w.done += int64(n)
		w.f.mu.Lock()
		file := w.f.files[w.name]
		if file != nil && w.done > file.done {
			file.done = w.done
		}
		w.f.report(false)
		w.f.mu.Unlock()
	}
	return n, err
}

func (f *fallbackProgress) begin(name string, size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file := f.files[name]
	if file == nil {
		file = &fallbackFile{}
		f.files[name] = file
	}
	if size > 0 {
		file.size = size
	}
	f.report(true)
}

func (f *fallbackProgress) end(name string, written int64, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	file := f.files[name]
	if file == nil {
		return
	}
	if err == nil && (file.size <= 0 || written >= file.size) {
		file.complete = true
		if file.size <= 0 {
			file.size = written
		}
	}
	f.report(true)
	if f.allComplete() && f.pending != "" && !f.closed {
		emit(f.emit, f.id, f.pending, f.pendingP)
		f.pending = ""
	}
}

// probeSize finds the size of a release file when the manifest omits it.
func (m *Manager) probeSize(ctx context.Context, url string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	resp, err := m.Client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
		return resp.ContentLength
	}
	return 0
}

// fallbackHarnessRelease reads only the manifest to learn the expected files
// when the full release plan (including SHA256SUMS) could not be prepared.
func (m *Manager) fallbackHarnessRelease(ctx context.Context, manifestURL, dest string) *harnessRelease {
	var hm harnessReleaseManifest
	if err := m.getJSON(ctx, releaseBase(manifestURL)+"/manifest.json", &hm); err != nil {
		return nil
	}
	rel := &harnessRelease{base: releaseBase(manifestURL)}
	if a := hm.Artifacts.Windows; a.File != "" && safeName.MatchString(a.File) {
		root := filepath.Join(dest, "install")
		current := a.SHA256 != "" && readStamp(filepath.Join(root, "archive.sha256")) == strings.ToLower(a.SHA256) &&
			exists(filepath.Join(root, "app", "yuve-release.json"))
		if !current {
			rel.files = append(rel.files, releaseFile{name: a.File, size: a.Size})
		}
	}
	if g := hm.Artifacts.GUI; g.File != "" && g.SHA256 != "" && safeName.MatchString(g.File) {
		guiDir := filepath.Join(dest, "gui")
		current := readStamp(filepath.Join(guiDir, ".archive.sha256")) == strings.ToLower(g.SHA256) &&
			exists(filepath.Join(guiDir, "Yuve Harness.exe"))
		if !current {
			rel.files = append(rel.files, releaseFile{name: g.File, size: g.Size})
		}
	}
	return rel
}
