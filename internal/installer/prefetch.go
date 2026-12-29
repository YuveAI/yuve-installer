package installer

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Pinned uv used by the Yuve Harness single exe (apps/windows-shell/runtime.go).
const (
	prefetchUVVersion  = "0.13.5"
	prefetchUVShaAMD64 = "a38b8d1902b7cfbc76b423ba1bb456f623f42064cdc72628b6075b89afd1019a"
	prefetchUVShaARM64 = "09f47edf90726084a70f9426f6e3ca4f46e9bf7cbf23b1716ec64d60b055fae3"
	prefetchPython     = "3.14"
)

func harnessSharedDir() string { return filepath.Join(harnessRuntimeDir(), "_shared") }

func pythonInstalled(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		n := strings.ToLower(d.Name())
		if n == "python.exe" || n == "python3" || n == "python" {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// prefetchHarnessToolchain downloads uv and the managed Python into the shared
// runtime folder while the Harness files are downloading, so --ensure-runtime
// does not spend time on them. Every failure is ignored: the Harness then
// sets the toolchain up itself, exactly as before.
func (m *Manager) prefetchHarnessToolchain(ctx context.Context, logf func(string, ...any)) {
	if runtime.GOOS != "windows" || os.Getenv("YUVE_LAUNCHER_NO_PREFETCH") == "1" {
		return
	}
	shared := harnessSharedDir()
	uvExe := filepath.Join(shared, "uv", "uv.exe")
	pyDir := filepath.Join(shared, "python")
	if !exists(uvExe) {
		t := time.Now()
		if err := m.fetchUV(ctx, uvExe); err != nil {
			logf("prefetch: uv: %v", err)
			return
		}
		logf("timing: prefetch uv %.1fs", time.Since(t).Seconds())
	}
	if pythonInstalled(pyDir) {
		return
	}
	t := time.Now()
	work, err := os.MkdirTemp("", "yuve-uv-")
	if err != nil {
		return
	}
	defer os.RemoveAll(work)
	cmd := exec.CommandContext(ctx, uvExe, "python", "install", prefetchPython)
	cmd.Env = append(os.Environ(),
		"UV_NO_CONFIG=1", "UV_PYTHON_INSTALL_BIN=0", "UV_NO_PROGRESS=1",
		"UV_CACHE_DIR="+filepath.Join(work, "cache"),
		"UV_PYTHON_INSTALL_DIR="+pyDir)
	hideWindow(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		logf("prefetch: python: %v (%s)", err, strings.TrimSpace(string(out)))
		return
	}
	logf("timing: prefetch python %.1fs", time.Since(t).Seconds())
}

func (m *Manager) fetchUV(ctx context.Context, dest string) error {
	target, want := "x86_64-pc-windows-msvc", prefetchUVShaAMD64
	if runtime.GOARCH == "arm64" {
		target, want = "aarch64-pc-windows-msvc", prefetchUVShaARM64
	}
	work, err := os.MkdirTemp("", "yuve-uv-dl-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	z := filepath.Join(work, "uv.zip")
	url := fmt.Sprintf("https://github.com/astral-sh/uv/releases/download/%s/uv-%s.zip", prefetchUVVersion, target)
	if err := m.download(ctx, url, z, 0, nil); err != nil {
		return err
	}
	if err := verifySHA256File(z, want); err != nil {
		return err
	}
	r, err := zip.OpenReader(z)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		if !strings.EqualFold(filepath.Base(f.Name), "uv.exe") || f.FileInfo().IsDir() {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			in.Close()
			return err
		}
		tmp := dest + ".prefetch"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			in.Close()
			return err
		}
		_, cerr := io.Copy(out, in)
		in.Close()
		if err := out.Close(); cerr == nil {
			cerr = err
		}
		if cerr != nil {
			_ = os.Remove(tmp)
			return cerr
		}
		if exists(dest) {
			_ = os.Remove(tmp)
			return nil
		}
		return os.Rename(tmp, dest)
	}
	return fmt.Errorf("uv.exe missing from uv archive")
}
