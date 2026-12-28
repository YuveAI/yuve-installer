package installer

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// FileSHA256 returns the lowercase hex SHA-256 of a file.
func FileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifySHA256 checks a file against an expected hex digest.
func VerifySHA256(p, want string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	if len(want) != 64 {
		return fmt.Errorf("invalid expected SHA-256 %q", want)
	}
	got, err := FileSHA256(p)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("checksum mismatch for %s", filepath.Base(p))
	}
	return nil
}

const (
	maxZipEntries = 20000
	maxZipBytes   = 4 << 30
)

// ExtractZip extracts a zip archive into dest, rejecting paths that escape dest.
func ExtractZip(zipPath, dest string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("cannot open archive: %w", err)
	}
	defer zr.Close()
	if len(zr.File) > maxZipEntries {
		return errors.New("archive has too many entries")
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	var total int64
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		clean := path.Clean(name)
		if clean == "." {
			continue
		}
		if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, ":") {
			return fmt.Errorf("archive entry %q escapes the target directory", f.Name)
		}
		target := filepath.Join(dest, filepath.FromSlash(clean))
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry %q is a symlink", f.Name)
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			rc.Close()
			return err
		}
		n, err := io.Copy(out, io.LimitReader(rc, maxZipBytes-total+1))
		total += n
		cerr := out.Close()
		rc.Close()
		if err != nil {
			return err
		}
		if cerr != nil {
			return cerr
		}
		if total > maxZipBytes {
			return errors.New("archive is too large")
		}
	}
	return nil
}

// SwapDir atomically replaces dest with staged. Both must be on the same volume.
// If dest exists it is moved aside first and removed afterwards; on failure it is restored.
func SwapDir(staged, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	backup := dest + ".old-" + fmt.Sprint(time.Now().UnixNano())
	hadOld := false
	if _, err := os.Stat(dest); err == nil {
		if err := renameRetry(dest, backup); err != nil {
			return fmt.Errorf("cannot move the previous version aside (is it running?): %w", err)
		}
		hadOld = true
	}
	if err := renameRetry(staged, dest); err != nil {
		if hadOld {
			_ = os.Rename(backup, dest)
		}
		return fmt.Errorf("cannot activate the new version: %w", err)
	}
	if hadOld {
		_ = os.RemoveAll(backup)
	}
	// Clean leftovers from earlier interrupted swaps.
	if olds, err := filepath.Glob(dest + ".old-*"); err == nil {
		for _, o := range olds {
			_ = os.RemoveAll(o)
		}
	}
	return nil
}

func renameRetry(from, to string) error {
	var err error
	for i := 0; i < 10; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(300 * time.Millisecond)
	}
	return err
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
