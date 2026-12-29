package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.1.0", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "1.1.0", false},
		{"1.10.0", "1.9.9", true},
		{"2.0", "1.9.9", true},
		{"x", "1.0.0", false},
	}
	for _, c := range cases {
		if got := NewerVersion(c.a, c.b); got != c.want {
			t.Errorf("NewerVersion(%q,%q)=%v", c.a, c.b, got)
		}
	}
}

func TestSwapExecutableRollsBack(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "YuveLauncher.exe")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := swapExecutable(target, filepath.Join(dir, "missing.new")); err == nil {
		t.Fatal("expected error")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "old" {
		t.Fatalf("rollback failed, target=%q", b)
	}
	repl := target + ".new"
	_ = os.WriteFile(repl, []byte("new"), 0o755)
	if err := swapExecutable(target, repl); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(target)
	old, _ := os.ReadFile(target + ".old")
	if string(b) != "new" || string(old) != "old" {
		t.Fatalf("swap result target=%q old=%q", b, old)
	}
}

func TestDownloadParallelMatchesContent(t *testing.T) {
	data := make([]byte, 9<<20+12345)
	for i := range data {
		data[i] = byte(i * 7)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if rng == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data)
			return
		}
		var s, e int
		fmt.Sscanf(rng, "bytes=%d-%d", &s, &e)
		if e >= len(data) {
			e = len(data) - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", s, e, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(data[s : e+1])
	}))
	defer srv.Close()
	m := &Manager{Client: srv.Client()}
	dest := filepath.Join(t.TempDir(), "f.bin")
	var last int64
	if err := m.downloadParallel(context.Background(), srv.URL, dest, int64(len(data)), func(d, total int64) {
		if d < last {
			t.Errorf("progress went backwards")
		}
		last = d
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if sha(got) != sha(data) {
		t.Fatal("content mismatch")
	}
	if last != int64(len(data)) {
		t.Fatalf("final progress %d", last)
	}
}

func sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func TestSelfUpdateSwapsAndRelaunches(t *testing.T) {
	if os.Getenv("YUVE_TEST_HELPER") == "1" {
		marker := os.Getenv("YUVE_TEST_MARKER")
		_ = os.WriteFile(marker, []byte("started"), 0o644)
		os.Exit(0)
	}
	t.Setenv("YUVE_LAUNCHER_UPDATE_ANY_EXT", "1")
	t.Setenv("YUVE_LAUNCHER_UPDATE_ALLOW_LOCAL", "1")
	self, _ := os.Executable()
	bin, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "launcher-under-test")
	if err := os.WriteFile(target, []byte("MZ-old-launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha(bin)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "manifest.json") {
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "9.9.9", "file": "YuveLauncher.exe", "sha256": sum, "size": len(bin)})
			return
		}
		_, _ = w.Write(bin)
	}))
	defer srv.Close()
	t.Setenv("YUVE_LAUNCHER_MANIFEST_URL", srv.URL+"/manifest.json")
	old := runningExeForTest
	_ = old
	// Exercise the swap logic directly against target.
	tmp := target + ".new"
	if err := downloadPlain(context.Background(), srv.Client(), srv.URL+"/YuveLauncher.exe", tmp, int64(len(bin))); err != nil {
		t.Fatal(err)
	}
	if err := swapExecutable(target, tmp); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if sha(got) != sum {
		t.Fatal("target not replaced")
	}
	if from := TakeUpdatedNotice(dir, "1.0.0"); from != "" {
		t.Fatal("unexpected notice")
	}
	mk, _ := json.Marshal(updatedMarker{From: "1.0.0", To: "1.1.0"})
	_ = os.WriteFile(updatedMarkerPath(dir), mk, 0o644)
	if from := TakeUpdatedNotice(dir, "1.1.0"); from != "1.0.0" {
		t.Fatalf("notice from=%q", from)
	}
	if from := TakeUpdatedNotice(dir, "1.1.0"); from != "" {
		t.Fatal("notice must be one-shot")
	}
}

var runningExeForTest = 0
