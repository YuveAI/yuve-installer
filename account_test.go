package main

import (
	"path/filepath"
	"testing"

	"github.com/YuveAI/yuve-installer/internal/auth"
)

func TestWindowActionsRequireSignIn(t *testing.T) {
	store := &auth.Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	a := &App{account: &auth.Service{Client: auth.NewClient(auth.DefaultServer, "1"), Store: store}}
	if a.requireAccount() == nil || a.Install("x") == nil || a.Launch("x") == nil {
		t.Fatal("guest actions were allowed")
	}
	if _, err := a.ChooseInstallDir(); err == nil {
		t.Fatal("guest folder change was allowed")
	}
	err := store.Write(&auth.Credentials{Server: auth.DefaultServer, UserID: "u", Email: "a@example.com", APIKey: "yv_x", SessionToken: "yls_x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.requireAccount(); err != nil {
		t.Fatal(err)
	}
}
