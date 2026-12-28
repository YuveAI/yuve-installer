package auth

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type meServer struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	calls  int
	auth   string
}

func newMe(t *testing.T, status int) (*meServer, *Service, chan State) {
	m := &meServer{status: status}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/auth/me" {
			w.WriteHeader(404)
			return
		}
		m.calls++
		m.auth = r.Header.Get("Authorization")
		w.WriteHeader(m.status)
		_, _ = w.Write([]byte(`{"ok":true,"authenticated":true,"uid":"u1","email":"new@example.com","name":"new"}`))
	}))
	t.Cleanup(m.Close)
	events := make(chan State, 32)
	s := &Service{Client: NewClient(m.URL, "1"), Store: &Store{Path: filepath.Join(t.TempDir(), "auth.json")}, OnChange: func(st State) { events <- st }}
	c := sample()
	c.Server = m.URL
	if err := s.Store.Write(c); err != nil {
		t.Fatal(err)
	}
	if st := s.State(); st.Status != "checking" {
		t.Fatalf("initial state %+v", st)
	}
	return m, s, events
}

func (m *meServer) set(status int) { m.mu.Lock(); m.status = status; m.mu.Unlock() }
func (m *meServer) count() int     { m.mu.Lock(); defer m.mu.Unlock(); return m.calls }

func TestVerifySessionOK(t *testing.T) {
	m, s, events := newMe(t, 200)
	st := s.VerifySession()
	if st.Status != "signed_in" || st.Email != "new@example.com" || st.Name != "new" {
		t.Fatalf("state %+v", st)
	}
	if m.auth != "Bearer yls_test" {
		t.Fatal("session token not sent")
	}
	c, err := s.Store.Read()
	if err != nil || c.Email != "new@example.com" || c.Name != "new" || c.SessionToken != "yls_test" {
		t.Fatalf("stored profile not updated: %v", err)
	}
	if s.lastVerifiedAt.IsZero() {
		t.Fatal("lastVerifiedAt not recorded")
	}
	waitFor(t, events, func(s State) bool { return s.Status == "signed_in" })
}

func TestVerifySessionRevoked(t *testing.T) {
	for _, code := range []int{401, 403} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			_, s, events := newMe(t, code)
			if st := s.VerifySession(); st.Status != "guest" {
				t.Fatalf("state %+v", st)
			}
			if _, err := os.Stat(s.Store.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("auth.json was kept")
			}
			waitFor(t, events, func(s State) bool { return s.Status == "guest" })
		})
	}
}

func TestVerifySessionOffline(t *testing.T) {
	m, s, events := newMe(t, 503)
	before, _ := os.ReadFile(s.Store.Path)
	if st := s.VerifySession(); st.Status != "offline" {
		t.Fatalf("5xx state %+v", st)
	}
	after, _ := os.ReadFile(s.Store.Path)
	if string(before) != string(after) {
		t.Fatal("auth.json changed while offline")
	}
	waitFor(t, events, func(s State) bool { return s.Status == "offline" })
	m.set(200)
	if st := s.VerifySession(); st.Status != "signed_in" {
		t.Fatalf("retry state %+v", st)
	}
	waitFor(t, events, func(s State) bool { return s.Status == "checking" })

	m2, s2, _ := newMe(t, 200)
	m2.Close()
	if st := s2.VerifySession(); st.Status != "offline" {
		t.Fatalf("network error state %+v", st)
	}
	if _, err := s2.Store.Read(); err != nil {
		t.Fatal("auth.json lost on network error")
	}
}

func TestVerifySessionTTL(t *testing.T) {
	m, s, _ := newMe(t, 200)
	now := time.Now()
	s.Now = func() time.Time { return now }
	s.VerifySessionIfStale()
	now = now.Add(9 * time.Minute)
	if st := s.VerifySessionIfStale(); st.Status != "signed_in" || m.count() != 1 {
		t.Fatalf("checked again within TTL: %d calls", m.count())
	}
	now = now.Add(2 * time.Minute)
	m.set(500)
	if st := s.VerifySessionIfStale(); st.Status != "signed_in" || m.count() != 2 {
		t.Fatalf("stale check: %+v %d", st, m.count())
	}
	m.set(401)
	if st := s.VerifySessionIfStale(); st.Status != "guest" || m.count() != 3 {
		t.Fatalf("revoked recheck: %+v %d", st, m.count())
	}
	if _, err := s.Store.Read(); !errors.Is(err, ErrSignedOut) {
		t.Fatal("revoked session kept")
	}
}
