package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// State is what the UI shows about the account. It never carries secrets.
type State struct {
	Status   string `json:"status"` // guest, checking, offline, waiting, signed_in
	UserID   string `json:"userId,omitempty"`
	Email    string `json:"email,omitempty"`
	Name     string `json:"name,omitempty"`
	Admin    bool   `json:"admin,omitempty"`
	UserCode string `json:"userCode,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Service runs the launcher's sign-in.
type Service struct {
	Client      *Client
	Store       *Store
	OpenBrowser func(string)
	OnChange    func(State)
	DeviceName  string

	mu     sync.Mutex
	cancel context.CancelFunc
	code   string
	link   string
	gen    int

	// Now overrides the clock in tests.
	Now func() time.Time

	verifyMu       sync.Mutex
	verifiedToken  string
	lastVerifiedAt time.Time
	admin          bool
	offline        bool
}

func (s *Service) emit(st State) {
	if s.OnChange != nil {
		s.OnChange(st)
	}
}

// State reports the current account state.
func (s *Service) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateLocked()
}

func (s *Service) stateLocked() State {
	if s.cancel != nil {
		return State{Status: "waiting", UserCode: s.code}
	}
	c, err := s.Store.Read()
	if err != nil || c.Server != s.Client.Server {
		return State{Status: "guest"}
	}
	if s.verifiedToken == "" || s.verifiedToken != c.SessionToken {
		if s.offline {
			return State{Status: "offline"}
		}
		return State{Status: "checking"}
	}
	return State{Status: "signed_in", UserID: c.UserID, Email: c.Email, Name: c.Name, Admin: s.admin}
}

// BrowserURL adds the sign-in mode to the verification address.
func BrowserURL(verification, mode string) string {
	if mode != "register" {
		mode = "login"
	}
	sep := "&"
	if !strings.Contains(verification, "?") {
		sep = "?"
	}
	return verification + sep + "mode=" + mode
}

// StartDeviceAuth starts a browser sign-in and returns once the browser is opened.
func (s *Service) StartDeviceAuth() (State, error) { return s.StartSignIn("login") }

// ReopenBrowser opens the pending sign-in page again.
func (s *Service) ReopenBrowser() {
	s.mu.Lock()
	link := s.link
	pending := s.cancel != nil
	s.mu.Unlock()
	if pending && link != "" && s.OpenBrowser != nil {
		s.OpenBrowser(link)
	}
}

// StartSignIn starts a browser sign-in in "register" or "login" mode and returns once the browser is opened.
func (s *Service) StartSignIn(mode string) (State, error) {
	s.mu.Lock()
	if s.cancel != nil {
		st := s.stateLocked()
		s.mu.Unlock()
		return st, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.gen++
	gen := s.gen
	s.cancel, s.code, s.link = cancel, "", ""
	st := s.stateLocked()
	s.mu.Unlock()
	s.emit(st)

	name := s.DeviceName
	if name == "" {
		name = "Yuve Launcher"
	}
	d, err := s.Client.StartDeviceAuth(ctx, name)
	if err != nil {
		s.finish(gen, nil, err)
		if errors.Is(err, context.Canceled) {
			return s.State(), nil
		}
		return s.State(), err
	}
	s.mu.Lock()
	if gen != s.gen {
		st := s.stateLocked()
		s.mu.Unlock()
		return st, nil
	}
	s.code = d.UserCode
	link := BrowserURL(d.VerificationURIComplete, mode)
	s.link = link
	st = s.stateLocked()
	s.mu.Unlock()
	s.emit(st)
	if s.OpenBrowser != nil {
		s.OpenBrowser(link)
	}
	go func() {
		creds, err := s.Client.Poll(ctx, d)
		s.finish(gen, creds, err)
	}()
	return st, nil
}

func (s *Service) finish(gen int, creds *Credentials, err error) {
	s.mu.Lock()
	if gen != s.gen {
		s.mu.Unlock()
		if creds != nil {
			// Approved just as the user cancelled: do not leave the grant behind.
			go s.revoke(creds)
		}
		return
	}
	s.cancel()
	s.cancel, s.code = nil, ""
	if err == nil && creds != nil {
		if err = s.Store.Write(creds); err != nil {
			go s.revoke(creds)
		} else {
			// The server has just issued this session.
			s.markVerified(creds.SessionToken)
		}
	}
	st := s.stateLocked()
	s.mu.Unlock()
	if err != nil && !errors.Is(err, context.Canceled) {
		st.Error = message(err)
	}
	s.emit(st)
}

func message(err error) string {
	var api *APIError
	if errors.As(err, &api) {
		return api.Error()
	}
	return "Could not sign in. Check your connection and try again."
}

// Cancel abandons a pending sign-in.
func (s *Service) Cancel() State {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel, s.code = nil, ""
		s.gen++
	}
	st := s.stateLocked()
	s.mu.Unlock()
	s.emit(st)
	return st
}

func (s *Service) revoke(c *Credentials) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.Client.Revoke(ctx, c)
}

// SignOut revokes the sign-in on the server and removes it from this computer.
func (s *Service) SignOut() (State, error) {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
		s.cancel, s.code = nil, ""
		s.gen++
	}
	s.mu.Unlock()
	creds, readErr := s.Store.Read()
	var revokeErr error
	if readErr == nil && creds.Server == s.Client.Server {
		revokeErr = s.revoke(creds)
	}
	err := s.Store.Delete()
	if err == nil {
		s.mu.Lock()
		s.verifiedToken, s.lastVerifiedAt, s.offline = "", time.Time{}, false
		s.mu.Unlock()
	}
	st := s.State()
	if err == nil && revokeErr != nil {
		st.Error = "Signed out on this computer, but Yuve could not be reached to end the session online."
	}
	s.emit(st)
	return st, err
}
