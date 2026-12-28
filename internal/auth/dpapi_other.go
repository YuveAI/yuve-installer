//go:build !windows

package auth

import (
	"errors"
	"os"
)

var errNoDPAPI = errors.New("DPAPI is only available on Windows")

// Protect is unavailable outside Windows; secrets are kept in the 0600 file instead.
func Protect([]byte) ([]byte, error) { return nil, errNoDPAPI }

// Unprotect is unavailable outside Windows.
func Unprotect([]byte) ([]byte, error) { return nil, errNoDPAPI }

const sealed = false

func replaceFile(from, to string) error { return os.Rename(from, to) }
