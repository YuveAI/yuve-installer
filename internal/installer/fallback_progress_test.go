//go:build !windows

package installer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

func TestHelperPowerShell(t *testing.T) {
	if os.Getenv("YUVE_TEST_HELPER_POWERSHELL") != "1" {
		return
	}
	base := os.Getenv("YUVE_RELEASE_URL")
	if base == "" {
		fmt.Println("missing release mirror")
		os.Exit(2)
	}
	fetch := func(name string) {
		fmt.Println("==> Downloading", name)
		resp, err := http.Get(base + "/" + name)
		if err != nil {
			fmt.Println(err)
			os.Exit(2)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 200 || len(b) != 4096 {
			fmt.Println("bad download", name, resp.StatusCode, len(b), err)
			os.Exit(2)
		}
	}
	fetch("yuve-0.2.2-windows.zip")
	fmt.Println("==> Installing dependencies")
	fetch("Yuve-Harness-Desktop-Windows.zip")
	fmt.Println("==> Yuve is installed")
	dest := filepath.Join(os.Getenv("YUVE_HOME"), "gui")
	os.MkdirAll(dest, 0o755)
	os.WriteFile(filepath.Join(dest, "Yuve Harness.exe"), []byte("#!/bin/sh\necho 0.2.2\n"), 0o755)
	os.Exit(0)
}

func TestHarnessFallbackReportsDownload(t *testing.T) {
	for _, mode := range []string{"missing checksums", "failed predownload", "unknown sizes"} {
		t.Run(mode, func(t *testing.T) {
			var cliRequests atomic.Int32
			body := strings.Repeat("x", 4096)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/install.ps1":
					io.WriteString(w, "YUVE_HOME "+strings.Repeat("#", 120))
				case "/manifest.json":
					size := 4096
					if mode == "unknown sizes" {
						size = 0
					}
					fmt.Fprintf(w, "{\"version\":\"0.2.2\",\"artifacts\":{\"windows\":{\"file\":\"yuve-0.2.2-windows.zip\",\"sha256\":\"aa\",\"size\":%d},\"windows_gui\":{\"file\":\"Yuve-Harness-Desktop-Windows.zip\",\"sha256\":\"bb\",\"size\":%d}}}", size, size)
				case "/SHA256SUMS":
					if mode == "missing checksums" {
						http.Error(w, "unavailable", 503)
						return
					}
					io.WriteString(w, "aa  yuve-0.2.2-windows.zip\nbb  Yuve-Harness-Desktop-Windows.zip\n")
				case "/yuve-0.2.2-windows.zip", "/Yuve-Harness-Desktop-Windows.zip":
					if mode == "failed predownload" && r.URL.Path == "/Yuve-Harness-Desktop-Windows.zip" && cliRequests.Add(1) == 1 {
						w.Header().Set("Content-Length", "4096")
						io.WriteString(w, body[:100])
						return
					}
					if r.Method == http.MethodHead {
						w.Header().Set("Content-Length", "4096")
						return
					}
					if mode == "unknown sizes" && r.Method == http.MethodGet {
						w.(http.Flusher).Flush() // chunked: size must come from HEAD
					}
					io.WriteString(w, body)
					w.(http.Flusher).Flush()
					time.Sleep(5 * time.Millisecond)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			os.MkdirAll(bin, 0o755)
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			helper := "#!/bin/sh\nexec '" + exe + "' -test.run=TestHelperPowerShell\n"
			if err := os.WriteFile(filepath.Join(bin, "powershell.exe"), []byte(helper), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("YUVE_TEST_HELPER_POWERSHELL", "1")

			store := config.Open(filepath.Join(dir, "data"))
			if _, err := New(store).SetInstallDir(filepath.Join(dir, "install")); err != nil {
				t.Fatal(err)
			}
			m := New(store)
			m.Client = srv.Client()
			p := catalog.Product{ID: "yuve-harness", Name: "Yuve Harness", Kind: "harness", Manifest: srv.URL + "/manifest.json",
				Installer: srv.URL + "/install.ps1", InstallSubdir: "harness", Executable: "gui/Yuve Harness.exe"}
			var mu sync.Mutex
			var events []Progress
			err = m.Install(context.Background(), p, func(pr Progress) {
				mu.Lock()
				events = append(events, pr)
				mu.Unlock()
			})
			if err != nil {
				t.Fatalf("install: %v; events: %+v", err, events)
			}
			full := false
			prev := 0
			for _, e := range events {
				if e.Percent < prev {
					t.Errorf("progress went backwards: %+v", events)
					break
				}
				prev = e.Percent
				if e.Stage == StageDownloading && e.Downloaded == 8192 && e.Total == 8192 && strings.Contains(e.Detail, "left") {
					full = true
				}
			}
			if !full {
				t.Fatalf("missing complete download telemetry: %+v", events)
			}
		})
	}
}
