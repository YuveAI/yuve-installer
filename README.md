<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/banner-yuve-dark.svg" />
    <img src="assets/banner-yuve-light.svg" alt="Yuve" width="320" />
  </picture>

  # Yuve Launcher

  Unified installer and utility launcher for Yuve

  <p>
    <a href="https://yuve.dev/installer/YuveLauncher.exe"><img src="assets/btn-windows.svg" alt="Download for Windows" height="40" /></a>
  </p>
</div>

---

`YuveLauncher.exe` is one Windows launcher for every Yuve utility. Download it once, choose an install folder, and install, open, update or remove each utility from the same window.

## Utilities

The list of utilities comes from [`catalog.json`](https://yuve.dev/installer/catalog.json), so a new product can be added without rebuilding `YuveLauncher.exe`.

| Utility | Description | Source |
| --- | --- | --- |
| Yuve Harness | CLI & AI agent runtime | `https://yuve.dev/install.ps1` |
| Yuve Desktop | Cross-platform Yuve chat client | `https://yuve.dev/download/windows/Yuve-Windows.zip` |

## How it works

- The launcher loads `https://yuve.dev/installer/catalog.json`, keeps the last good copy, and falls back to the catalog embedded at build time.
- The chosen install folder and installed versions are stored in `%APPDATA%\Yuve\launcher.json`. The default folder is `%LOCALAPPDATA%\Yuve`.
- Yuve Desktop is downloaded, checked against the SHA-256 in `latest.json`, unpacked and swapped into `<install folder>\desktop` atomically. A Start Menu shortcut is created.
- Yuve Harness is installed as `Yuve Harness.exe` directly in the install folder, next to `YuveLauncher.exe`, and checked with `--version`. A Start Menu shortcut opens it. An older `<install folder>\harness` layout is still recognized and is lifted into the install folder on the next Harness install or update.
- Downloads are verified before anything already installed is replaced, so a failed update leaves the previous version in place.
- Closing the window hides Yuve Launcher in the notification area and keeps it running. Minimizing leaves the window on the taskbar. Click the tray icon to show the window again, or choose Quit to exit. Opening Yuve Launcher again restores the hidden window.

## Catalog options

`catalog/catalog.json` accepts these optional fields, and `catalog/icons/*.svg` and `*.ico` are published to `https://yuve.dev/installer/icons/`.

| Field | Scope | Effect |
| --- | --- | --- |
| `iconUrl` | product | Card icon from `https://yuve.dev/...`; the built-in icon is used if it cannot load. |
| `launchArgs` | product | Arguments passed when the utility is opened. |
| `shortcutName` | product | Start Menu shortcut name; defaults to `name`. |
| `shortcutIconUrl` | product | `.ico` from `https://yuve.dev/...` used for the Start Menu shortcut; falls back to the executable's icon. |
| `env` | product | Extra environment variables set when the utility is opened. |
| `minLauncherVersion` | catalog | Older launchers show an update banner. |
| `notice` | catalog | `{"text": "...", "url": "https://yuve.dev/..."}` banner above the cards. |

## Sign-in

The launcher window requires a Yuve account. On startup it confirms the saved sign-in with yuve.dev before unlocking. **Sign up** and **Sign in** open `https://yuve.dev/connect` in the browser. The resulting sign-in is stored in `%USERPROFILE%\.yuve\auth.json` with its credentials encrypted by Windows DPAPI, and Yuve Harness and Yuve Desktop pick it up from there. **Sign out** revokes it on the server and removes it from this computer.

## Command line

```text
YuveLauncher.exe --list
YuveLauncher.exe --install yuve-desktop --dir C:\Yuve --silent
YuveLauncher.exe --update yuve-harness --silent
YuveLauncher.exe --uninstall yuve-desktop --silent
```

## Development

```text
go test -race ./...
wails build -platform windows/amd64 -trimpath
```

The UI lives in `frontend/dist` (plain HTML, CSS and JavaScript). Pushes to `main` run `.github/workflows/release-edge.yml`, which builds and tests `YuveLauncher.exe` on `windows-latest` and publishes `YuveLauncher.exe`, `catalog.json`, `manifest.json` and `SHA256SUMS` to `https://yuve.dev/installer/`.

Release checksums are listed in [`SHA256SUMS`](https://yuve.dev/installer/SHA256SUMS).
