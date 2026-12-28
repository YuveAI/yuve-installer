// Package auth signs the launcher in through the browser and keeps the shared Yuve sign-in.
package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Schema is the version of the shared auth.json contract.
const Schema = 1

// Credentials is one launcher sign-in.
type Credentials struct {
	Server       string
	UserID       string
	Email        string
	Name         string
	APIKey       string
	SessionToken string
	UpdatedAt    time.Time
}

// ErrSignedOut means there is no launcher sign-in on this computer.
var ErrSignedOut = errors.New("not signed in")

// Fields owned by the launcher. Yuve Harness keeps its own entries in the same file.
var fields = []string{"schema", "server", "user_id", "email", "name", "api_key_dpapi", "session_token_dpapi", "api_key", "session_token"}

// Store reads and writes ~/.yuve/auth.json.
type Store struct{ Path string }

// DefaultPath is %USERPROFILE%.yuveauth.json on Windows and ~/.yuve/auth.json elsewhere.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".yuve", "auth.json"), nil
}

type document map[string]json.RawMessage

func (d document) str(k string) string {
	var s string
	_ = json.Unmarshal(d[k], &s)
	return s
}

func (d document) set(k string, v any) {
	b, _ := json.Marshal(v)
	d[k] = b
}

func (d document) owned() bool {
	var schema int
	_ = json.Unmarshal(d["schema"], &schema)
	return schema == Schema && d.str("user_id") != ""
}

func (s *Store) load() (document, error) {
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("ï»¿"))
	var d document
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("auth.json is not valid JSON: %w", err)
	}
	if d == nil {
		d = document{}
	}
	return d, nil
}

// Read returns the stored sign-in.
func (s *Store) Read() (*Credentials, error) {
	d, err := s.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrSignedOut
	}
	if err != nil {
		return nil, err
	}
	if !d.owned() {
		return nil, ErrSignedOut
	}
	c := &Credentials{Server: d.str("server"), UserID: d.str("user_id"), Email: d.str("email"), Name: d.str("name")}
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, d.str("updated_at"))
	if c.APIKey, err = secret(d, "api_key"); err != nil {
		return nil, err
	}
	if c.SessionToken, err = secret(d, "session_token"); err != nil {
		return nil, err
	}
	if c.APIKey == "" || c.SessionToken == "" {
		return nil, ErrSignedOut
	}
	return c, nil
}

func secret(d document, name string) (string, error) {
	if !sealed {
		return d.str(name), nil
	}
	v := d.str(name + "_dpapi")
	if v == "" {
		return "", nil
	}
	blob, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", err
	}
	plain, err := Unprotect(blob)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func putSecret(d document, name, value string) error {
	if !sealed {
		d.set(name, value)
		return nil
	}
	blob, err := Protect([]byte(value))
	if err != nil {
		return err
	}
	d.set(name+"_dpapi", base64.StdEncoding.EncodeToString(blob))
	return nil
}

// Write stores a sign-in atomically, keeping entries that belong to Yuve Harness.
func (s *Store) Write(c *Credentials) error {
	if c.UserID == "" || c.APIKey == "" || c.SessionToken == "" {
		return errors.New("incomplete sign-in")
	}
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()
	d, err := s.load()
	if errors.Is(err, os.ErrNotExist) {
		d = document{}
	} else if err != nil {
		return err
	}
	for _, k := range fields {
		delete(d, k)
	}
	d.set("schema", Schema)
	d.set("server", c.Server)
	d.set("user_id", c.UserID)
	d.set("email", c.Email)
	d.set("name", c.Name)
	if err := putSecret(d, "api_key", c.APIKey); err != nil {
		return err
	}
	if err := putSecret(d, "session_token", c.SessionToken); err != nil {
		return err
	}
	at := c.UpdatedAt
	if at.IsZero() {
		at = time.Now()
	}
	d.set("updated_at", at.UTC().Format(time.RFC3339))
	return s.save(d)
}

// Delete removes the sign-in. The file itself goes unless Yuve Harness still keeps entries in it.
func (s *Store) Delete() error {
	if _, err := os.Stat(s.Path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()
	d, err := s.load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !d.owned() {
		return nil
	}
	for _, k := range fields {
		delete(d, k)
	}
	if hasHarnessData(d) {
		return s.save(d)
	}
	if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func hasHarnessData(d document) bool {
	for k, v := range d {
		if k == "version" || k == "updated_at" {
			continue
		}
		switch string(bytes.TrimSpace(v)) {
		case "", "null", "{}", "[]", `""`:
			continue
		}
		return true
	}
	return false
}

func (s *Store) save(d document) error {
	body, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.Path)
	f, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(body, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// A reader on Windows can briefly hold the destination open.
	for i := 0; ; i++ {
		if err = replaceFile(tmp, s.Path); err == nil || i == 10 {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// lock takes the same auth.lock that Yuve Harness uses for this file.
func (s *Store) lock() (func(), error) {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := s.Path
	if ext := filepath.Ext(name); ext != "" {
		name = name[:len(name)-len(ext)]
	}
	f, err := os.OpenFile(name+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := tryLock(f); err == nil {
			return func() { unlock(f); f.Close() }, nil
		} else if time.Now().After(deadline) {
			f.Close()
			return nil, fmt.Errorf("auth.json is busy: %w", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
