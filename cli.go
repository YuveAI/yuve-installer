package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/YuveAI/yuve-installer/internal/installer"
)

const usage = `Yuve Launcher

Usage:
  YuveLauncher.exe                                   open the launcher window
  YuveLauncher.exe --list [--json]
  YuveLauncher.exe --install <id> [--dir <path>] [--silent]
  YuveLauncher.exe --update <id> [--dir <path>] [--silent]
  YuveLauncher.exe --uninstall <id> [--silent]
  YuveLauncher.exe --launch <id>
`

// runCLI handles headless flags. handled is false when the GUI should start.
func runCLI(args []string) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	attachConsole()
	if logPath := os.Getenv("YUVE_SETUP_LOG"); logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			os.Stdout = f
			os.Stderr = f
		}
	}
	fs := flag.NewFlagSet("YuveLauncher", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	list := fs.Bool("list", false, "")
	asJSON := fs.Bool("json", false, "")
	install := fs.String("install", "", "")
	update := fs.String("update", "", "")
	uninstall := fs.String("uninstall", "", "")
	launchID := fs.String("launch", "", "")
	dir := fs.String("dir", "", "")
	_ = fs.Bool("silent", false, "")
	showVersion := fs.Bool("version", false, "")
	help := fs.Bool("help", false, "")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
		fmt.Fprint(os.Stderr, usage)
		return 2, true
	}
	if *help {
		fmt.Print(usage)
		return 0, true
	}
	if *showVersion {
		fmt.Println("Yuve Launcher " + launcherVersion)
		return 0, true
	}

	app, err := newApp()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
		return 1, true
	}
	ctx := context.Background()
	if *dir != "" {
		abs, err := filepath.Abs(*dir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
			return 1, true
		}
		c, _, err := app.catalog(ctx, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
			return 1, true
		}
		// A command-line folder change also moves installed utilities.
		if _, err := app.manager.ChangeInstallDir(ctx, abs, c.Products, true); err != nil {
			fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
			return 1, true
		}
	}

	switch {
	case *list:
		st, err := app.GetState()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
			return 1, true
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st)
			return 0, true
		}
		fmt.Println("Install folder:", st.InstallDir)
		for _, p := range st.Products {
			status := "not installed"
			if p.Installed {
				status = "installed " + p.InstalledVersion
			}
			fmt.Printf("%-14s %-14s latest %-10s %s\n", p.ID, p.Name, p.LatestVersion, status)
		}
		return 0, true
	case *install != "":
		return app.cliOp(ctx, *install, "install"), true
	case *update != "":
		return app.cliOp(ctx, *update, "update"), true
	case *uninstall != "":
		return app.cliOp(ctx, *uninstall, "uninstall"), true
	case *launchID != "":
		p, err := app.product(*launchID)
		if err == nil {
			err = app.manager.Launch(p)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
			return 1, true
		}
		return 0, true
	}
	fmt.Fprint(os.Stderr, usage)
	return 2, true
}

func (a *App) cliOp(ctx context.Context, id, op string) int {
	p, err := a.product(id)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Yuve Launcher:", err)
		return 1
	}
	last := ""
	emit := func(pr installer.Progress) {
		if pr.Done {
			return
		}
		line := fmt.Sprintf("%s: %s (%d%%)", p.Name, pr.Stage, pr.Percent)
		if pr.Stage != last {
			fmt.Println(line)
			last = pr.Stage
		}
	}
	switch op {
	case "install":
		err = a.manager.Install(ctx, p, emit)
	case "update":
		err = a.manager.Update(ctx, p, emit)
	case "uninstall":
		err = a.manager.Uninstall(ctx, p, emit)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Yuve Launcher: %s %s failed: %v\n", op, p.Name, err)
		return 1
	}
	fmt.Printf("%s: %s complete\n", p.Name, op)
	return 0
}
