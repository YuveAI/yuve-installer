package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
)

// ErrFilesInUse is returned when installed files cannot be moved because a Yuve app is running.
var ErrFilesInUse = errors.New("Close running Yuve apps before moving the install folder")

// forceCopyMove makes moveTree take the copy path, to test cross-volume moves.
var forceCopyMove bool

// FolderPlan describes what changing the install folder to Target would do.
type FolderPlan struct {
	Current   string `json:"current"`
	Target    string `json:"target"`
	Changed   bool   `json:"changed"`
	Installed int    `json:"installed"`
}

type moveItem struct {
	id          string
	product     catalog.Product
	known       bool
	rec         config.Installed
	src         string
	dst         string
	harnessFile string // set when Harness is a single executable in the install folder
	copied      bool   // destination is a copy; the source is removed after the commit
	done        bool   // files are at dst
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// isInside reports whether child is strictly below parent.
func isInside(parent, child string) bool {
	rel, err := filepath.Rel(filepath.Clean(parent), filepath.Clean(child))
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		rel = strings.ToLower(rel)
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func cleanTarget(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", errors.New("choose an absolute folder path")
	}
	return filepath.Clean(dir), nil
}

// productSource returns the directory of an installed product and whether it is installed.
func productSource(cfg *config.Config, id string, rec config.Installed, products []catalog.Product) (string, catalog.Product, bool, bool) {
	for _, p := range products {
		if p.ID == id {
			dir := productDir(cfg, p)
			if rec.Path != "" && !exists(exePath(dir, p)) && exists(rec.Path) {
				dir = rec.Path
			}
			if p.Kind == "harness" {
				if exe := resolvedExePath(cfg.InstallDir, p); exists(exe) && samePath(filepath.Dir(exe), cfg.InstallDir) {
					return cfg.InstallDir, p, true, true
				}
				legacy := legacyHarnessDir(cfg, p)
				if exists(resolvedExePath(legacy, p)) {
					return legacy, p, true, true
				}
			}
			return dir, p, true, exists(resolvedExePath(dir, p))
		}
	}
	if rec.Path != "" {
		return rec.Path, catalog.Product{ID: id}, false, exists(rec.Path)
	}
	return "", catalog.Product{ID: id}, false, false
}

func installedCount(cfg *config.Config, products []catalog.Product) int {
	n := 0
	for id, rec := range cfg.Products {
		if _, _, _, ok := productSource(cfg, id, rec, products); ok {
			n++
		}
	}
	return n
}

// PlanInstallDir validates a new install folder without changing anything.
func (m *Manager) PlanInstallDir(dir string, products []catalog.Product) (*FolderPlan, error) {
	target, err := cleanTarget(dir)
	if err != nil {
		return nil, err
	}
	cfg, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	plan := &FolderPlan{Current: cfg.InstallDir, Target: target, Installed: installedCount(cfg, products)}
	if samePath(cfg.InstallDir, target) {
		return plan, nil
	}
	plan.Changed = true
	if err := validateTarget(cfg, target, products); err != nil {
		return nil, err
	}
	return plan, nil
}

func validateTarget(cfg *config.Config, target string, products []catalog.Product) error {
	if st, err := os.Stat(target); err == nil && !st.IsDir() {
		return errors.New("the selected path is a file, not a folder")
	}
	old := cfg.InstallDir
	if old != "" && (isInside(old, target) || isInside(target, old)) {
		return errors.New("choose a folder outside the current install folder")
	}
	for id, rec := range cfg.Products {
		src, p, known, ok := productSource(cfg, id, rec, products)
		if !ok {
			continue
		}
		if isInside(src, target) || samePath(src, target) {
			return errors.New("choose a folder outside the installed Yuve apps")
		}
		dst := movedPath(cfg, target, id, rec, p, known, src)
		if isInside(dst, src) {
			return errors.New("choose a folder outside the installed Yuve apps")
		}
		if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 && !samePath(dst, src) {
			return fmt.Errorf("%s already contains files; choose an empty folder", dst)
		} else if err == nil && !samePath(dst, src) {
			// empty directory is fine
		} else if st, serr := os.Stat(dst); serr == nil && !st.IsDir() {
			return fmt.Errorf("%s already exists and is not a folder", dst)
		}
	}
	return nil
}

func movedPath(cfg *config.Config, target, id string, rec config.Installed, p catalog.Product, known bool, src string) string {
	if known && p.Kind == "harness" && samePath(src, cfg.InstallDir) {
		return target
	}
	if known && p.InstallSubdir != "" {
		return filepath.Join(target, filepath.FromSlash(p.InstallSubdir))
	}
	if rec.Path != "" && cfg.InstallDir != "" {
		if rel, err := filepath.Rel(cfg.InstallDir, rec.Path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.Join(target, rel)
		}
	}
	return filepath.Join(target, filepath.Base(src))
}

func (m *Manager) beginExclusive() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.moving || len(m.busy) > 0 {
		return errors.New("wait for the current operation to finish before changing the install folder")
	}
	m.moving = true
	return nil
}

func (m *Manager) endExclusive() {
	m.mu.Lock()
	m.moving = false
	m.mu.Unlock()
}

// ChangeInstallDir switches the install folder. Installed products are moved into it
// only when move is true; with installed products and move false it asks for confirmation.
func (m *Manager) ChangeInstallDir(ctx context.Context, dir string, products []catalog.Product, move bool) (string, error) {
	if err := m.beginExclusive(); err != nil {
		return "", err
	}
	defer m.endExclusive()
	plan, err := m.PlanInstallDir(dir, products)
	if err != nil {
		return "", err
	}
	if !plan.Changed {
		return plan.Current, nil
	}
	if plan.Installed > 0 && !move {
		return "", errors.New("confirm moving the installed files first")
	}
	if err := os.MkdirAll(plan.Target, 0o755); err != nil {
		return "", fmt.Errorf("cannot use this folder: %w", err)
	}
	if plan.Installed > 0 {
		if err := m.moveInstalled(ctx, plan.Target, products); err != nil {
			return "", err
		}
	} else {
		if _, err := m.Store.Update(func(c *config.Config) error {
			c.InstallDir = plan.Target
			return nil
		}); err != nil {
			return "", err
		}
	}
	relocateLauncher(m, plan.Current, plan.Target)
	cfg, err := m.Store.Load()
	if err != nil {
		return "", err
	}
	return cfg.InstallDir, nil
}

func (m *Manager) moveInstalled(ctx context.Context, target string, products []catalog.Product) error {
	cfg, err := m.Store.Load()
	if err != nil {
		return err
	}
	if err := validateTarget(cfg, target, products); err != nil {
		return err
	}
	var items []*moveItem
	ids := make([]string, 0, len(cfg.Products))
	for id := range cfg.Products {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rec := cfg.Products[id]
		src, p, known, ok := productSource(cfg, id, rec, products)
		if !ok {
			continue
		}
		item := &moveItem{id: id, product: p, known: known, rec: rec, src: src,
			dst: movedPath(cfg, target, id, rec, p, known, src)}
		if p.Kind == "harness" && samePath(src, cfg.InstallDir) {
			item.harnessFile = resolvedExePath(src, p)
		}
		items = append(items, item)
	}

	rollback := func() {
		for i := len(items) - 1; i >= 0; i-- {
			it := items[i]
			if !it.done {
				continue
			}
			if it.product.Kind == "harness" {
				_ = rewritePaths(it.dst, it.dst, it.src)
			}
			if it.harnessFile != "" {
				moved := filepath.Join(it.dst, filepath.Base(it.harnessFile))
				if it.copied {
					_ = os.Remove(moved)
					continue
				}
				_ = os.Rename(moved, it.harnessFile)
				continue
			}
			if it.copied {
				_ = os.RemoveAll(it.dst)
				continue
			}
			if err := os.Rename(it.dst, it.src); err != nil && it.product.Kind == "harness" {
				_ = rewritePaths(it.dst, it.src, it.dst)
			}
		}
	}

	for _, it := range items {
		if it.harnessFile != "" {
			if err := probeMovableFn(it.harnessFile); err != nil {
				rollback()
				return moveError(err)
			}
			if err := os.MkdirAll(it.dst, 0o755); err != nil {
				rollback()
				return fmt.Errorf("cannot use this folder: %w", err)
			}
			dstExe := filepath.Join(it.dst, filepath.Base(it.harnessFile))
			if exists(dstExe) {
				rollback()
				return fmt.Errorf("%s already exists; choose an empty folder", dstExe)
			}
			copied, err := moveTree(it.harnessFile, dstExe)
			if err != nil {
				rollback()
				return moveError(err)
			}
			it.copied, it.done = copied, true
			continue
		}
		if err := probeMovableFn(it.src); err != nil {
			rollback()
			return moveError(err)
		}
		if err := os.MkdirAll(filepath.Dir(it.dst), 0o755); err != nil {
			rollback()
			return fmt.Errorf("cannot use this folder: %w", err)
		}
		if entries, err := os.ReadDir(it.dst); err == nil {
			if len(entries) > 0 {
				rollback()
				return fmt.Errorf("%s already contains files; choose an empty folder", it.dst)
			}
			_ = os.Remove(it.dst)
		}
		copied, err := moveTree(it.src, it.dst)
		if err != nil {
			rollback()
			return moveError(err)
		}
		it.copied, it.done = copied, true
		if it.product.Kind == "harness" || !it.known {
			if err := rewritePaths(it.dst, it.src, it.dst); err != nil {
				rollback()
				return fmt.Errorf("could not update Yuve Harness paths: %w", err)
			}
		}
	}

	_, err = m.Store.Update(func(c *config.Config) error {
		c.InstallDir = target
		for _, it := range items {
			rec := c.Products[it.id]
			rec.Path = it.dst
			c.Products[it.id] = rec
		}
		return nil
	})
	if err != nil {
		rollback()
		return fmt.Errorf("could not save the new install folder: %w", err)
	}

	for _, it := range items {
		if it.copied {
			if it.harnessFile != "" {
				_ = os.Remove(it.harnessFile)
			} else {
				_ = removeAllRetry(it.src)
			}
		}
		if it.product.Kind == "harness" && it.harnessFile == "" {
			replaceInUserPath(filepath.Join(it.src, "bin"), filepath.Join(it.dst, "bin"))
		}
		if it.known {
			m.refreshShortcut(ctx, it)
		}
	}
	return nil
}

// refreshShortcut points the product's Start Menu shortcut at the moved files.
func (m *Manager) refreshShortcut(ctx context.Context, it *moveItem) {
	name := installedShortcut(it.rec, it.product)
	if name == "" || !catalog.SafeShortcutName(name) {
		return
	}
	exe := resolvedExePath(it.dst, it.product)
	icon := exe + ",0"
	if ico := filepath.Join(it.dst, shortcutIconFile); exists(ico) {
		icon = ico + ",0"
	} else if it.product.ShortcutIconURL != "" {
		icon = m.shortcutIcon(ctx, it.product, it.dst, exe)
	}
	s := shortcutFor(it.product, it.dst, exe, icon)
	s.Name = name
	_ = writeShortcut(s)
}

func moveError(err error) error {
	if errors.Is(err, ErrFilesInUse) || isLocked(err) {
		return ErrFilesInUse
	}
	return fmt.Errorf("could not move the installed files: %w", err)
}

// probeMovable checks that a directory can be renamed, which fails while files inside are open on Windows.
var probeMovableFn = probeMovable

func probeMovable(src string) error {
	probe := src + ".yuve-move-check"
	_ = os.Remove(probe)
	if err := os.Rename(src, probe); err != nil {
		if isLocked(err) || os.IsPermission(err) {
			return ErrFilesInUse
		}
		return err
	}
	if err := os.Rename(probe, src); err != nil {
		return fmt.Errorf("could not restore %s after checking it: %w", src, err)
	}
	return nil
}

// moveTree moves src to dst, copying when the two are on different volumes.
// copied reports that src still exists and must be removed after the commit.
func moveTree(src, dst string) (bool, error) {
	if !forceCopyMove {
		err := os.Rename(src, dst)
		if err == nil {
			return false, nil
		}
		if !isCrossDevice(err) {
			return false, err
		}
	}
	if err := copyTree(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return true, err
	}
	if err := verifyTree(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return true, err
	}
	return true, nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(out, in)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			return err
		default:
			return nil // sockets and pipes are not part of an installation
		}
	})
}

func verifyTree(src, dst string) error {
	count := func(root string) (int, int64, error) {
		n, size := 0, int64(0)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			n++
			if info.Mode().IsRegular() {
				size += info.Size()
			}
			return nil
		})
		return n, size, err
	}
	n1, s1, err := count(src)
	if err != nil {
		return err
	}
	n2, s2, err := count(dst)
	if err != nil {
		return err
	}
	if n1 != n2 || s1 != s2 {
		return errors.New("the copied files do not match the original installation")
	}
	return nil
}

// rewritePaths replaces the old product directory with the new one in text files
// such as yuve.pth, pyvenv.cfg and venv activation scripts.
func rewritePaths(root, old, new string) error {
	old = filepath.Clean(old)
	new = filepath.Clean(new)
	if old == new {
		return nil
	}
	pairs := [][2]string{{old, new}}
	if strings.Contains(old, `\`) {
		pairs = append(pairs, [2]string{strings.ReplaceAll(old, `\`, `\\`), strings.ReplaceAll(new, `\`, `\\`)})
		pairs = append(pairs, [2]string{filepath.ToSlash(old), filepath.ToSlash(new)})
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil || info.Size() > 4<<20 {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.IndexByte(b, 0) >= 0 {
			return nil
		}
		out := b
		for _, pair := range pairs {
			out = bytes.ReplaceAll(out, []byte(pair[0]), []byte(pair[1]))
		}
		if bytes.Equal(out, b) {
			return nil
		}
		return os.WriteFile(p, out, info.Mode().Perm())
	})
}
