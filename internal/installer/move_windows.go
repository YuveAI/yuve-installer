//go:build windows

package installer

import (
	"errors"
	"os"
	"syscall"
)

const (
	errNotSameDevice    = syscall.Errno(17)
	errSharingViolation = syscall.Errno(32)
	errLockViolation    = syscall.Errno(33)
	errAccessDenied     = syscall.Errno(5)
	errDirNotEmpty      = syscall.Errno(145)
)

func errnoOf(err error) syscall.Errno {
	var e syscall.Errno
	if errors.As(err, &e) {
		return e
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		_ = errors.As(le.Err, &e)
	}
	return e
}

func isCrossDevice(err error) bool { return errnoOf(err) == errNotSameDevice }

func isLocked(err error) bool {
	switch errnoOf(err) {
	case errSharingViolation, errLockViolation, errAccessDenied:
		return true
	}
	return false
}
