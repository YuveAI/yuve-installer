package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func sample() *Credentials {
	return &Credentials{Server: DefaultServer, UserID: "u1", Email: "a@example.com", Name: "a", APIKey: "yv_test", SessionToken: "yls_test"}
}

func TestStore(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), ".yuve", "auth.json")}
	if _, err := s.Read(); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("empty store: %v", err)
	}
	if err := s.Write(sample()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Read()
	if err != nil || got.APIKey != "yv_test" || got.SessionToken != "yls_test" || got.Email != "a@example.com" || got.UpdatedAt.IsZero() {
		t.Fatalf("read: %+v %v", got, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(s.Path)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("auth.json still exists")
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
}

func TestStoreKeepsHarnessEntries(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	_ = os.WriteFile(s.Path, []byte(`{"version":1,"providers":{"x":{"k":1}}}`), 0o600)
	if _, err := s.Read(); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("harness store read as sign-in: %v", err)
	}
	if err := s.Write(sample()); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(); err != nil {
		t.Fatal(err)
	}
	d, err := s.load()
	if err != nil || d["providers"] == nil || d["user_id"] != nil || d["api_key"] != nil || d["api_key_dpapi"] != nil {
		t.Fatalf("after delete: %v %v", d, err)
	}
	_ = os.WriteFile(s.Path, []byte(`{"version":1,"providers":{}}`), 0o600)
	_ = s.Write(sample())
	_ = s.Delete()
	if _, err := os.Stat(s.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("empty auth.json left behind")
	}
}

type fakeServer struct {
	*httptest.Server
	mu       sync.Mutex
	polls    int
	approve  bool
	deny     bool
	revoked  map[string]string
	platform string
}

func newFake(t *testing.T) *fakeServer {
	f := &fakeServer{}
	fail := func(w http.ResponseWriter, status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": map[string]any{"code": code, "message": code, "interval": 1}})
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		defer f.mu.Unlock()
		switch r.URL.Path {
		case "/api/v1/auth/device/start":
			f.platform = in["platform"]
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "device_code": "yvdc_0123456789", "user_code": "ABCD-EFGH",
				"verification_uri_complete": f.URL + "/connect?code=ABCD-EFGH", "expires_in": 100000, "interval": 1})
		case "/api/v1/auth/device/poll":
			f.polls++
			switch {
			case f.deny:
				fail(w, 403, "access_denied")
			case !f.approve || f.polls < 2:
				fail(w, 428, "authorization_pending")
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "api_key": "yv_test", "session_token": "yls_test",
					"user_id": "u1", "email": "a@example.com", "name": "a"})
			}
		case "/api/v1/auth/device/revoke":
			in["auth"] = r.Header.Get("Authorization")
			f.revoked = in
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			fail(w, 404, "not_found")
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func newService(t *testing.T, f *fakeServer) (*Service, chan State, chan string) {
	c := NewClient(f.URL, "1.0.0")
	c.Unit = time.Millisecond
	events, opened := make(chan State, 32), make(chan string, 4)
	s := &Service{Client: c, Store: &Store{Path: filepath.Join(t.TempDir(), "auth.json")},
		OpenBrowser: func(u string) { opened <- u }, OnChange: func(st State) { events <- st }}
	return s, events, opened
}

func waitFor(t *testing.T, events chan State, ok func(State) bool) State {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case st := <-events:
			if ok(st) {
				return st
			}
		case <-timeout:
			t.Fatal("timed out waiting for auth state")
		}
	}
}

func TestDeviceFlow(t *testing.T) {
	f := newFake(t)
	f.approve = true
	s, events, opened := newService(t, f)
	st, err := s.StartDeviceAuth()
	if err != nil || st.Status != "waiting" || st.UserCode != "ABCD-EFGH" {
		t.Fatalf("start: %+v %v", st, err)
	}
	if u := <-opened; u != f.URL+"/connect?code=ABCD-EFGH&mode=login" {
		t.Fatalf("opened %s", u)
	}
	in := waitFor(t, events, func(s State) bool { return s.Status == "signed_in" })
	if in.Email != "a@example.com" {
		t.Fatalf("signed in: %+v", in)
	}
	if c, err := s.Store.Read(); err != nil || c.APIKey != "yv_test" {
		t.Fatalf("stored: %v", err)
	}
	out, err := s.SignOut()
	if err != nil || out.Status != "guest" || out.Error != "" {
		t.Fatalf("sign out: %+v %v", out, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.platform != "launcher" || f.revoked["api_key"] != "yv_test" || f.revoked["auth"] != "Bearer yls_test" {
		t.Fatalf("server saw %q %v", f.platform, f.revoked)
	}
	if _, err := os.Stat(s.Store.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("auth.json left after sign-out")
	}
}

func TestStartSignInModes(t *testing.T) {
	for mode, want := range map[string]string{"register": "register", "login": "login", "": "login", "other": "login"} {
		f := newFake(t)
		s, _, opened := newService(t, f)
		if _, err := s.StartSignIn(mode); err != nil {
			t.Fatal(err)
		}
		exp := f.URL + "/connect?code=ABCD-EFGH&mode=" + want
		if u := <-opened; u != exp {
			t.Fatalf("%q opened %s", mode, u)
		}
		s.ReopenBrowser()
		if u := <-opened; u != exp {
			t.Fatalf("reopened %s", u)
		}
		s.Cancel()
		s.ReopenBrowser()
		if len(opened) != 0 {
			t.Fatal("reopened a cancelled sign-in")
		}
	}
	if u := BrowserURL("https://yuve.dev/connect", "register"); u != "https://yuve.dev/connect?mode=register" {
		t.Fatal(u)
	}
}

func TestCancelAndDeny(t *testing.T) {
	f := newFake(t)
	s, events, _ := newService(t, f)
	if _, err := s.StartDeviceAuth(); err != nil {
		t.Fatal(err)
	}
	if st := s.Cancel(); st.Status != "guest" {
		t.Fatalf("cancel: %+v", st)
	}
	f.mu.Lock()
	f.deny = true
	f.mu.Unlock()
	if _, err := s.StartDeviceAuth(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, events, func(s State) bool { return s.Status == "guest" && s.Error == "access_denied" })
}

func TestSignOutOffline(t *testing.T) {
	f := newFake(t)
	s, _, _ := newService(t, f)
	c := sample()
	c.Server = f.URL
	_ = s.Store.Write(c)
	f.Close()
	st, err := s.SignOut()
	if err != nil || st.Status != "guest" || st.Error == "" {
		t.Fatalf("offline sign-out: %+v %v", st, err)
	}
}

func TestRejectsForeignVerificationURI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"device_code":"x","user_code":"y","verification_uri_complete":"https://example.com/connect"}`))
	}))
	defer srv.Close()
	if _, err := NewClient(srv.URL, "1").StartDeviceAuth(context.Background(), "t"); err == nil {
		t.Fatal("foreign address accepted")
	}
}
