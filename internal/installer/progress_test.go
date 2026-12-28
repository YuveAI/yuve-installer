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
	"testing"
	"time"
)

func TestFormatDownloadDetail(t *testing.T) {
	mb := int64(1024 * 1024)
	cases := []struct {
		done, total int64
		speed       float64
		want        string
	}{
		{int64(112.4 * float64(mb)), int64(183.7 * float64(mb)), 14.2 * float64(mb), "112.4 MB / 71.3 MB left · 14.2 MB/s"},
		{int64(42.1 * float64(mb)), 0, 8.5 * float64(mb), "42.1 MB · 8.5 MB/s"},
		{200 * mb, 100 * mb, 0, "200.0 MB / 0 B left"},
		{0, 0, 0, ""},
	}
	for _, c := range cases {
		if got := FormatDownloadDetail(c.done, c.total, c.speed); got != c.want {
			t.Errorf("FormatDownloadDetail(%d,%d,%v) = %q, want %q", c.done, c.total, c.speed, got, c.want)
		}
	}
	if got := FormatSpeed(512 * 1024); got != "512.0 KB/s" {
		t.Errorf("FormatSpeed = %q", got)
	}
	if got := FormatBytes(3 * 1024 * mb); got != "3.0 GB" {
		t.Errorf("FormatBytes = %q", got)
	}
}

func TestTrackerIsMonotonic(t *testing.T) {
	var got []Progress
	tr := newTracker(func(p Progress) { got = append(got, p) })
	now := time.Unix(0, 0)
	tr.now = func() time.Time { return now }

	tr.emit(Progress{ID: "h", Stage: StageDownloading, Percent: 3})
	now = now.Add(time.Second)
	tr.emit(Progress{ID: "h", Stage: StageDownloading, Percent: 40, Downloaded: 40, Total: 100, Speed: -1})
	now = now.Add(time.Second)
	tr.emit(Progress{ID: "h", Stage: StageDownloading, Percent: 60, Downloaded: 60, Total: 100, Speed: -1})
	tr.emit(Progress{ID: "h", Stage: StageInstalling, Percent: 65})
	// Script output used to flip back to Downloading at 15% and 25%.
	tr.emit(Progress{ID: "h", Stage: StageDownloading, Percent: 15})
	tr.emit(Progress{ID: "h", Stage: StageDownloading, Percent: 25})
	tr.emit(Progress{ID: "h", Stage: StageChecking, Percent: 40})
	tr.emit(Progress{ID: "h", Stage: StageSettingUp, Percent: 92})
	tr.emit(Progress{ID: "h", Stage: "Done", Percent: 100, Done: true})

	prev := 0
	rank := 0
	for _, p := range got {
		if p.Percent < prev {
			t.Fatalf("percent went backwards: %+v in %+v", p, got)
		}
		prev = p.Percent
		if p.Done {
			continue
		}
		if r := stageRank(p.Stage); r < rank {
			t.Fatalf("stage went backwards: %+v in %+v", p, got)
		}
		rank = stageRank(p.Stage)
	}
	if got[4].Stage != StageInstalling || got[4].Percent != 65 || got[5].Stage != StageInstalling {
		t.Fatalf("backwards events were not held: %+v", got)
	}
	if got[2].Speed <= 0 || !strings.Contains(got[1].Detail, "left") {
		t.Fatalf("download telemetry missing: %+v", got[2])
	}
}

func harnessUpstream(t *testing.T) (*httptest.Server, map[string]string) {
	files := map[string]string{
		"manifest.json":                    `{"version":"0.2.1","artifacts":{"windows":{"file":"yuve-0.2.1-windows.zip","sha256":"aa","size":5},"windows_gui":{"file":"Yuve-Harness-Desktop-Windows.zip","sha256":"bb","size":7}}}`,
		"SHA256SUMS":                       "cc  yuve-0.2.1.tar.gz\naa  yuve-0.2.1-windows.zip\nbb  Yuve-Harness-Desktop-Windows.zip\n",
		"yuve-0.2.1-windows.zip":           "cli!!",
		"Yuve-Harness-Desktop-Windows.zip": "gui!!!!",
		"extra.txt":                        "proxied",
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, files
}

func TestHarnessPredownloadAndMirror(t *testing.T) {
	up, files := harnessUpstream(t)
	m := &Manager{Client: up.Client()}
	dir := t.TempDir()
	dest := filepath.Join(t.TempDir(), "harness")
	rel, err := m.planHarnessRelease(context.Background(), up.URL+"/manifest.json", dest, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel.files) != 2 || rel.files[0].name != "yuve-0.2.1-windows.zip" || rel.files[1].size != 7 {
		t.Fatalf("unexpected plan: %+v", rel.files)
	}
	for _, f := range rel.files {
		if err := m.download(context.Background(), rel.base+"/"+f.name, filepath.Join(dir, f.name), f.size, nil); err != nil {
			t.Fatal(err)
		}
	}
	mr, err := startReleaseMirror(dir, rel.base, up.Client())
	if err != nil {
		t.Fatal(err)
	}
	defer mr.Close()
	if !strings.HasPrefix(mr.URL(), "http://127.0.0.1:") {
		t.Fatalf("mirror is not loopback: %s", mr.URL())
	}
	for _, name := range []string{"manifest.json", "SHA256SUMS", "yuve-0.2.1-windows.zip", "Yuve-Harness-Desktop-Windows.zip", "extra.txt"} {
		resp, err := http.Get(mr.URL() + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(b) != files[name] {
			t.Errorf("%s: status %d body %q", name, resp.StatusCode, b)
		}
	}

	// Already installed and current: nothing large is planned again.
	os.MkdirAll(filepath.Join(dest, "install", "app"), 0o755)
	os.WriteFile(filepath.Join(dest, "install", "app", "yuve-release.json"), []byte("{}"), 0o644)
	os.WriteFile(filepath.Join(dest, "install", "archive.sha256"), []byte("AA\n"), 0o644)
	os.MkdirAll(filepath.Join(dest, "gui"), 0o755)
	os.WriteFile(filepath.Join(dest, "gui", "Yuve Harness.exe"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dest, "gui", ".archive.sha256"), []byte("bb"), 0o644)
	rel, err = m.planHarnessRelease(context.Background(), up.URL+"/manifest.json", dest, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(rel.files) != 0 {
		t.Fatalf("expected no downloads for a current install, got %+v", rel.files)
	}
}

func TestHarnessEnvUsesMirror(t *testing.T) {
	env := harnessEnv(`C:\Yuve\harness`, "http://127.0.0.1:5555")
	found := false
	for _, kv := range env {
		if kv == "YUVE_RELEASE_URL=http://127.0.0.1:5555" {
			found = true
		}
	}
	if !found {
		t.Fatal("YUVE_RELEASE_URL not set to the mirror")
	}
	_ = fmt.Sprint
}
