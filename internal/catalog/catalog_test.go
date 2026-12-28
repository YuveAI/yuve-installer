package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const good = `{"schema":1,"products":[
 {"id":"yuve-harness","name":"Yuve Harness","description":"CLI & AI agent runtime","kind":"harness","manifest":"https://yuve.dev/releases/latest/manifest.json","installer":"https://yuve.dev/install.ps1","installSubdir":"harness","executable":"bin/yuve.cmd"},
 {"id":"yuve-desktop","name":"Yuve Desktop","description":"Cross-platform Yuve chat client","kind":"desktop","manifest":"https://yuve.dev/download/windows/latest.json","download":"https://yuve.dev/download/windows/Yuve-Windows.zip","installSubdir":"desktop","executable":"Yuve.exe"}]}`

func TestParseValid(t *testing.T) {
	c, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Products) != 2 {
		t.Fatalf("want 2 products, got %d", len(c.Products))
	}
	if p, ok := c.Find("yuve-desktop"); !ok || p.InstallSubdir != "desktop" {
		t.Fatalf("desktop product missing: %+v", p)
	}
}

func TestEmbeddedCatalogIsValid(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "catalog", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(data); err != nil {
		t.Fatal(err)
	}
}

func TestParseRejectsBadCatalogs(t *testing.T) {
	cases := map[string]string{
		"not json":      `{`,
		"schema":        `{"schema":2,"products":[{"id":"a","name":"A","kind":"desktop","download":"https://x/y","installSubdir":"a","executable":"a.exe"}]}`,
		"empty":         `{"schema":1,"products":[]}`,
		"traversal":     `{"schema":1,"products":[{"id":"a","name":"A","kind":"desktop","download":"https://x/y","installSubdir":"../a","executable":"a.exe"}]}`,
		"http download": `{"schema":1,"products":[{"id":"a","name":"A","kind":"desktop","download":"http://x/y","installSubdir":"a","executable":"a.exe"}]}`,
		"duplicate":     `{"schema":1,"products":[{"id":"a","name":"A","kind":"desktop","download":"https://x/y","installSubdir":"a","executable":"a.exe"},{"id":"a","name":"B","kind":"desktop","download":"https://x/y","installSubdir":"b","executable":"b.exe"}]}`,
		"bad id":        `{"schema":1,"products":[{"id":"A B","name":"A","kind":"desktop","download":"https://x/y","installSubdir":"a","executable":"a.exe"}]}`,
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLoaderRemoteCacheEmbedded(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(good))
	}))
	l := &Loader{URL: srv.URL, CacheDir: dir, Embedded: []byte(good)}
	_, src, err := l.Load(context.Background())
	if err != nil || src != SourceRemote {
		t.Fatalf("remote: %v %s", err, src)
	}
	if _, err := os.Stat(filepath.Join(dir, "catalog.cache.json")); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	srv.Close()
	_, src, err = l.Load(context.Background())
	if err != nil || src != SourceCache {
		t.Fatalf("cache: %v %s", err, src)
	}
	_ = os.Remove(filepath.Join(dir, "catalog.cache.json"))
	_, src, err = l.Load(context.Background())
	if err != nil || src != SourceEmbedded {
		t.Fatalf("embedded: %v %s", err, src)
	}
}

func TestLoaderIgnoresInvalidRemote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not a catalog</html>"))
	}))
	defer srv.Close()
	l := &Loader{URL: srv.URL, CacheDir: t.TempDir(), Embedded: []byte(good)}
	_, src, err := l.Load(context.Background())
	if err != nil || src != SourceEmbedded {
		t.Fatalf("want embedded fallback, got %v %s", err, src)
	}
}
