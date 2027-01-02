package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/YuveAI/yuve-installer/internal/auth"
	"github.com/YuveAI/yuve-installer/internal/catalog"
	"github.com/YuveAI/yuve-installer/internal/config"
	"github.com/YuveAI/yuve-installer/internal/installer"
)

//go:embed catalog/catalog.json
var embeddedCatalog []byte

// App is bound to the frontend.
type App struct {
	ctx     context.Context
	store   *config.Store
	manager *installer.Manager
	loader  *catalog.Loader
	account *auth.Service

	mu  sync.Mutex
	cat *catalog.Catalog

	updatedFrom string

	quitting  atomic.Bool
	trayAlive atomic.Bool
	trayOnce  sync.Once
}

// State is the full UI state.
type State struct {
	InstallDir     string                   `json:"installDir"`
	Source         string                   `json:"source"`
	Products       []installer.ProductState `json:"products"`
	LauncherUpdate bool                     `json:"launcherUpdate,omitempty"`
	UpdatedFrom    string                   `json:"updatedFrom,omitempty"`
	UpdatedTo      string                   `json:"updatedTo,omitempty"`
	Notice         *catalog.Notice          `json:"notice,omitempty"`
}

// launcherDownload is where the update banner sends the user.
const launcherDownload = "https://yuve.dev/installer/YuveLauncher.exe"

// OpenLauncherDownload opens the download of the latest launcher.
func (a *App) OpenLauncherDownload() { a.openBrowser(launcherDownload) }

// OpenNotice opens the link of the current catalog notice.
func (a *App) OpenNotice() {
	c, _, err := a.catalog(context.Background(), false)
	if err == nil && c.Notice != nil && catalog.AllowedURL(c.Notice.URL) {
		a.openBrowser(c.Notice.URL)
	}
}

func newApp() (*App, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	store := config.Open(dir)
	url := os.Getenv("YUVE_CATALOG_URL")
	authPath, err := auth.DefaultPath()
	if err != nil {
		return nil, err
	}
	a := &App{
		store:   store,
		manager: installer.New(store),
		loader:  &catalog.Loader{URL: url, CacheDir: dir, Embedded: embeddedCatalog},
	}
	a.account = &auth.Service{
		Client:      auth.NewClient(auth.DefaultServer, launcherVersion),
		Store:       &auth.Store{Path: authPath},
		DeviceName:  "Yuve Launcher",
		OpenBrowser: a.openBrowser,
		OnChange: func(s auth.State) {
			if a.ctx != nil {
				runtime.EventsEmit(a.ctx, "auth:changed", s)
			}
		},
	}
	return a, nil
}

// selfUpdate installs a newer published launcher and relaunches it.
func (a *App) selfUpdate() bool {
	dir, err := config.Dir()
	if err != nil {
		return false
	}
	out := installer.SelfUpdate(context.Background(), a.manager.Client, launcherVersion, dir, nil)
	return out.Updated
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if dir, err := config.Dir(); err == nil {
		a.updatedFrom = installer.TakeUpdatedNotice(dir, launcherVersion)
	}
	go a.account.VerifySessionIfStale()
	go a.manager.EnsureLauncherShortcut()
	a.setupSystemTray(ctx)
}

func (a *App) catalog(ctx context.Context, refresh bool) (*catalog.Catalog, string, error) {
	a.mu.Lock()
	cached := a.cat
	a.mu.Unlock()
	if cached != nil && !refresh {
		return cached, "", nil
	}
	c, src, err := a.loader.Load(ctx)
	if err != nil {
		return nil, "", err
	}
	a.mu.Lock()
	a.cat = c
	a.mu.Unlock()
	return c, string(src), nil
}

func (a *App) product(id string) (catalog.Product, error) {
	c, _, err := a.catalog(context.Background(), false)
	if err != nil {
		return catalog.Product{}, err
	}
	p, ok := c.Find(id)
	if !ok {
		return catalog.Product{}, fmt.Errorf("unknown product %q", id)
	}
	return p, nil
}

// GetState returns the install folder and product list.
func (a *App) GetState() (*State, error) {
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	c, src, err := a.catalog(ctx, true)
	if err != nil {
		return nil, err
	}
	cfg, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	products, err := a.manager.States(ctx, c)
	if err != nil {
		return nil, err
	}
	st := &State{InstallDir: cfg.InstallDir, Source: src, Products: products,
		LauncherUpdate: c.NeedsNewerLauncher(launcherVersion), Notice: c.Notice}
	if a.updatedFrom != "" {
		st.UpdatedFrom, st.UpdatedTo = a.updatedFrom, launcherVersion
	}
	return st, nil
}

func (a *App) emit(p installer.Progress) {
	if a.ctx != nil {
		runtime.EventsEmit(a.ctx, "install:progress", p)
	}
}

func (a *App) run(id string, op func(context.Context, catalog.Product, installer.Emit) error) error {
	if err := a.requireAccount(); err != nil {
		return err
	}
	p, err := a.product(id)
	if err != nil {
		a.emit(installer.Progress{ID: id, Done: true, Error: err.Error(), Stage: "Failed"})
		return err
	}
	go func() {
		_ = op(context.Background(), p, a.emit)
	}()
	return nil
}

// Install starts installing a product; progress arrives as install:progress events.
func (a *App) Install(id string) error {
	if err := a.requireFreshAccount(); err != nil {
		return err
	}
	return a.run(id, a.manager.Install)
}

// Update installs the latest version of a product.
func (a *App) Update(id string) error {
	if err := a.requireFreshAccount(); err != nil {
		return err
	}
	return a.run(id, a.manager.Update)
}

// Uninstall removes a product.
func (a *App) Uninstall(id string) error { return a.run(id, a.manager.Uninstall) }

// Launch starts an installed product.
func (a *App) Launch(id string) error {
	if err := a.requireAccount(); err != nil {
		return err
	}
	p, err := a.product(id)
	if err != nil {
		return err
	}
	return a.manager.Launch(p)
}

// FolderChoice is the result of picking a new install folder.
type FolderChoice struct {
	InstallDir   string `json:"installDir"`
	Target       string `json:"target"`
	NeedsConfirm bool   `json:"needsConfirm"`
	Installed    int    `json:"installed"`
}

// LaunchConsole opens the product's command-line interface in a console window.
func (a *App) LaunchConsole(id string) error {
	if err := a.requireAccount(); err != nil {
		return err
	}
	p, err := a.product(id)
	if err != nil {
		return err
	}
	return a.manager.LaunchConsole(p)
}

// ChooseInstallDir opens the native folder picker. When nothing is installed the
// folder is changed immediately; otherwise the choice is returned for confirmation.
func (a *App) ChooseInstallDir() (*FolderChoice, error) {
	if err := a.requireAccount(); err != nil {
		return nil, err
	}
	cfg, err := a.store.Load()
	if err != nil {
		return nil, err
	}
	def := cfg.InstallDir
	if _, err := os.Stat(def); err != nil {
		def = ""
	}
	chosen, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Choose where to install Yuve",
		DefaultDirectory: def,
	})
	if err != nil {
		return nil, err
	}
	if chosen == "" {
		return &FolderChoice{InstallDir: cfg.InstallDir}, nil
	}
	c, _, err := a.catalog(context.Background(), false)
	if err != nil {
		return nil, err
	}
	plan, err := a.manager.PlanInstallDir(chosen, c.Products)
	if err != nil {
		return nil, err
	}
	if !plan.Changed {
		return &FolderChoice{InstallDir: plan.Current}, nil
	}
	if plan.Installed > 0 {
		return &FolderChoice{InstallDir: plan.Current, Target: plan.Target, NeedsConfirm: true, Installed: plan.Installed}, nil
	}
	dir, err := a.manager.ChangeInstallDir(context.Background(), plan.Target, c.Products, false)
	if err != nil {
		return nil, err
	}
	return &FolderChoice{InstallDir: dir}, nil
}

// MoveInstallDir moves the installed utilities into target and stores it as the install folder.
func (a *App) MoveInstallDir(target string) (string, error) {
	if err := a.requireAccount(); err != nil {
		return "", err
	}
	c, _, err := a.catalog(context.Background(), false)
	if err != nil {
		return "", err
	}
	return a.manager.ChangeInstallDir(context.Background(), target, c.Products, true)
}
