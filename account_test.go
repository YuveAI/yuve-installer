package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/YuveAI/yuve-installer/internal/auth"
)

func TestWindowActionsRequireSignIn(t *testing.T) {
	var status atomic.Int32
	status.Store(200)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"authenticated":true,"uid":"u","email":"a@example.com"}`))
	}))
	defer srv.Close()
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	now := time.Now()
	var last auth.State
	a := &App{account: &auth.Service{Client: auth.NewClient(srv.URL, "1"), Store: store,
		Now: func() time.Time { return now }, OnChange: func(s auth.State) { last = s }}}
	if a.requireAccount() == nil || a.Install("x") == nil || a.Launch("x") == nil {
		t.Fatal("guest actions were allowed")
	}
	if _, err := a.ChooseInstallDir(); err == nil {
		t.Fatal("guest folder change was allowed")
	}
	err := store.Write(&auth.Credentials{Server: srv.URL, UserID: "u", Email: "a@example.com", APIKey: "yv_x", SessionToken: "yls_x"})
	if err != nil {
		t.Fatal(err)
	}
	if a.GetAuth().Status != "checking" || a.requireAccount() == nil {
		t.Fatal("unverified session unlocked the window")
	}
	if st := a.VerifySession(); st.Status != "signed_in" {
		t.Fatalf("verify: %+v", st)
	}
	if err := a.requireAccount(); err != nil {
		t.Fatal(err)
	}
	status.Store(401)
	now = now.Add(11 * time.Minute)
	if a.Install("x") == nil || last.Status != "guest" {
		t.Fatalf("revoked session was allowed to install: %+v", last)
	}
}
