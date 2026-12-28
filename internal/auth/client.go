package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultServer is the Yuve account server.
const DefaultServer = "https://yuve.dev"

// Client talks to the device sign-in endpoints.
type Client struct {
	Server  string
	HTTP    *http.Client
	Version string
	// Unit scales the poll interval; tests shorten it.
	Unit time.Duration
}

// NewClient returns a client for server, or DefaultServer when empty.
func NewClient(server, version string) *Client {
	if server == "" {
		server = DefaultServer
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 4
	transport.IdleConnTimeout = 90 * time.Second
	return &Client{Server: strings.TrimRight(server, "/"), HTTP: &http.Client{Timeout: 20 * time.Second, Transport: transport}, Version: version, Unit: time.Second}
}

// DeviceCode is a pending browser sign-in.
type DeviceCode struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// APIError is an error answered by the server.
type APIError struct {
	Status   int
	Code     string `json:"code"`
	Message  string `json:"message"`
	Interval int    `json:"interval"`
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("sign-in failed (%d)", e.Status)
}

func (c *Client) post(ctx context.Context, path, bearer string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Server+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "YuveLauncher/"+c.Version)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var env struct {
			Error APIError `json:"error"`
		}
		_ = json.Unmarshal(raw, &env)
		env.Error.Status = res.StatusCode
		return &env.Error
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// StartDeviceAuth opens a new device sign-in.
func (c *Client) StartDeviceAuth(ctx context.Context, deviceName string) (*DeviceCode, error) {
	var d DeviceCode
	err := c.post(ctx, "/api/v1/auth/device/start", "", map[string]string{
		"platform": "launcher", "device_name": deviceName, "app_version": c.Version,
	}, &d)
	if err != nil {
		return nil, err
	}
	if d.DeviceCode == "" || d.UserCode == "" {
		return nil, errors.New("the server did not return a sign-in code")
	}
	if d.VerificationURIComplete == "" {
		d.VerificationURIComplete = d.VerificationURI
	}
	if !c.sameOrigin(d.VerificationURIComplete) {
		return nil, errors.New("the server returned an unexpected sign-in address")
	}
	if d.Interval <= 0 {
		d.Interval = 3
	}
	if d.ExpiresIn <= 0 {
		d.ExpiresIn = 600
	}
	return &d, nil
}

func (c *Client) sameOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	s, err := url.Parse(c.Server)
	return err == nil && u.Scheme == s.Scheme && strings.EqualFold(u.Host, s.Host) && u.User == nil
}

type pollResult struct {
	APIKey       string `json:"api_key"`
	SessionToken string `json:"session_token"`
	UserID       string `json:"user_id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	User         struct {
		UID    string `json:"uid"`
		UserID string `json:"user_id"`
		Email  string `json:"email"`
		Login  string `json:"login"`
		Name   string `json:"name"`
	} `json:"user"`
}

func first(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// Poll waits until the device sign-in is approved, declined, expired or cancelled.
func (c *Client) Poll(ctx context.Context, d *DeviceCode) (*Credentials, error) {
	unit := c.Unit
	if unit <= 0 {
		unit = time.Second
	}
	interval := d.Interval
	deadline := time.Now().Add(time.Duration(d.ExpiresIn) * unit)
	failures := 0
	for {
		t := time.NewTimer(time.Duration(interval) * unit)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, ctx.Err()
		case <-t.C:
		}
		if time.Now().After(deadline) {
			return nil, &APIError{Status: 410, Code: "expired_token", Message: "The sign-in code has expired. Try again."}
		}
		var r pollResult
		err := c.post(ctx, "/api/v1/auth/device/poll", "", map[string]string{"device_code": d.DeviceCode}, &r)
		if err == nil {
			creds := &Credentials{
				Server:       c.Server,
				UserID:       first(r.UserID, r.User.UserID, r.User.UID),
				Email:        first(r.Email, r.User.Email, r.User.Login),
				Name:         first(r.Name, r.User.Name),
				APIKey:       r.APIKey,
				SessionToken: r.SessionToken,
				UpdatedAt:    time.Now().UTC(),
			}
			if creds.UserID == "" || creds.APIKey == "" || creds.SessionToken == "" {
				return nil, errors.New("the server did not return launcher credentials")
			}
			return creds, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var api *APIError
		if errors.As(err, &api) {
			switch api.Code {
			case "authorization_pending":
				failures = 0
				continue
			case "slow_down":
				interval = max(interval+2, api.Interval)
				continue
			}
			if api.Status < 500 && api.Status != 429 {
				return nil, err
			}
		}
		if failures++; failures > 10 {
			return nil, err
		}
	}
}

// Revoke ends a launcher sign-in on the server.
func (c *Client) Revoke(ctx context.Context, creds *Credentials) error {
	err := c.post(ctx, "/api/v1/auth/device/revoke", creds.SessionToken, map[string]string{
		"api_key": creds.APIKey, "session_token": creds.SessionToken,
	}, nil)
	var api *APIError
	if errors.As(err, &api) && api.Status == http.StatusUnauthorized {
		return nil // already ended
	}
	return err
}

// Profile is the account the server confirmed for a session.
type Profile struct {
	Authenticated bool   `json:"authenticated"`
	UID           string `json:"uid"`
	UserID        string `json:"user_id"`
	Email         string `json:"email"`
	Name          string `json:"name"`
	Ops           struct {
		Roles []string `json:"roles"`
	} `json:"ops"`
}

func (p *Profile) Admin() bool {
	if p == nil {
		return false
	}
	for _, role := range p.Ops.Roles {
		if role == "admin" || role == "superadmin" {
			return true
		}
	}
	return false
}

// Me asks the server whether a launcher session is still valid.
func (c *Client) Me(ctx context.Context, sessionToken string) (*Profile, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Server+"/api/v1/auth/me", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "YuveLauncher/"+c.Version)
	req.Header.Set("Authorization", "Bearer "+sessionToken)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return nil, &APIError{Status: res.StatusCode}
	}
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	p.UserID = first(p.UserID, p.UID)
	if !p.Authenticated || p.UserID == "" {
		return nil, errors.New("the server did not confirm the session")
	}
	return &p, nil
}
