//go:build windows

package auth

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestDPAPIRoundTrip(t *testing.T) {
	secret := []byte("yv_roundtrip_secret")
	blob, err := Protect(secret)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, secret) {
		t.Fatal("DPAPI blob contains the plaintext")
	}
	got, err := Unprotect(blob)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("roundtrip: %q %v", got, err)
	}
	blob[len(blob)-1] ^= 0xff
	if _, err := Unprotect(blob); err == nil {
		t.Fatal("tampered blob was accepted")
	}
}

func TestStoreNeverWritesPlaintext(t *testing.T) {
	s := &Store{Path: filepath.Join(t.TempDir(), "auth.json")}
	if err := s.Write(sample()); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(s.Path)
	for _, bad := range []string{"yv_test", "yls_test", "\"api_key\"", "\"session_token\""} {
		if bytes.Contains(raw, []byte(bad)) {
			t.Fatalf("found %s on disk", bad)
		}
	}
	for _, want := range []string{"api_key_dpapi", "session_token_dpapi"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("missing %s", want)
		}
	}
}
