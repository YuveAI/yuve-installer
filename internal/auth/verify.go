package auth

import (
	"context"
	"errors"
	"net/http"
	"time"
)

const (
	verifyTimeout = 3 * time.Second
	// VerifyTTL is how long a confirmed session is trusted before it is checked again.
	VerifyTTL = 10 * time.Minute
)

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) markVerified(token string) {
	s.verifiedToken, s.lastVerifiedAt, s.offline = token, s.now(), false
}

// VerifySession checks the stored session with the server.
func (s *Service) VerifySession() State { return s.verify(false) }

// VerifySessionIfStale checks the session only when it is unconfirmed or the last check is older than VerifyTTL.
func (s *Service) VerifySessionIfStale() State { return s.verify(true) }

func (s *Service) verify(ifStale bool) State {
	s.verifyMu.Lock()
	defer s.verifyMu.Unlock()

	s.mu.Lock()
	if s.cancel != nil {
		st := s.stateLocked()
		s.mu.Unlock()
		return st
	}
	c, err := s.Store.Read()
	if err != nil || c.Server != s.Client.Server {
		st := s.stateLocked()
		s.mu.Unlock()
		return st
	}
	verified := s.verifiedToken != "" && s.verifiedToken == c.SessionToken
	if ifStale && verified && s.now().Sub(s.lastVerifiedAt) <= VerifyTTL {
		st := s.stateLocked()
		s.mu.Unlock()
		return st
	}
	if ifStale && !verified && s.offline {
		st := s.stateLocked()
		s.mu.Unlock()
		return st
	}
	wasOffline := s.offline
	s.offline = false
	gen := s.gen
	s.mu.Unlock()
	if wasOffline && !verified {
		s.emit(State{Status: "checking"})
	}

	ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
	p, err := s.Client.Me(ctx, c.SessionToken)
	cancel()

	s.mu.Lock()
	cur, rerr := s.Store.Read()
	if gen != s.gen || rerr != nil || cur.SessionToken != c.SessionToken {
		st := s.stateLocked()
		s.mu.Unlock()
		return st
	}
	var api *APIError
	switch {
	case err == nil && p.UserID == cur.UserID:
		s.admin = p.Admin()
		email, name := first(p.Email, cur.Email), first(p.Name, cur.Name)
		if email != cur.Email || name != cur.Name {
			cur.Email, cur.Name, cur.UpdatedAt = email, name, s.now().UTC()
			_ = s.Store.Write(cur)
		}
		s.markVerified(cur.SessionToken)
	case err == nil || (errors.As(err, &api) && (api.Status == http.StatusUnauthorized || api.Status == http.StatusForbidden)):
		s.verifiedToken, s.lastVerifiedAt = "", time.Time{}
		s.offline = s.Store.Delete() != nil
	case !verified:
		s.offline = true
	}
	st := s.stateLocked()
	s.mu.Unlock()
	s.emit(st)
	return st
}
