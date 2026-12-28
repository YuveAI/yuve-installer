//go:build windows

package auth

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	crypt32           = windows.NewLazySystemDLL("crypt32.dll")
	procProtectData   = crypt32.NewProc("CryptProtectData")
	procUnprotectData = crypt32.NewProc("CryptUnprotectData")
	uiForbidden       = uintptr(0x1) // CRYPTPROTECT_UI_FORBIDDEN
)

type dataBlob struct {
	size uint32
	data *byte
}

func dpapi(proc *windows.LazyProc, in []byte) ([]byte, error) {
	if len(in) == 0 {
		return nil, errors.New("empty secret")
	}
	src := dataBlob{size: uint32(len(in)), data: &in[0]}
	var dst dataBlob
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(&src)), 0, 0, 0, 0, uiForbidden, uintptr(unsafe.Pointer(&dst)))
	if ok == 0 {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.data)))
	out := make([]byte, dst.size)
	copy(out, unsafe.Slice(dst.data, dst.size))
	return out, nil
}

// Protect encrypts a secret for the current Windows user.
func Protect(in []byte) ([]byte, error) { return dpapi(procProtectData, in) }

// Unprotect decrypts a secret sealed by Protect.
func Unprotect(in []byte) ([]byte, error) { return dpapi(procUnprotectData, in) }

const sealed = true

func replaceFile(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
