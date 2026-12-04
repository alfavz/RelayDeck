# RelayDeck

Lightweight Windows desktop control center for `scrcpy`, `gnirehtet`, offline USB file transfers, and quick text/URL bridging between Android and Windows over ADB — packaged as a single `.exe` with zero console windows.

## Download

- **Windows 64-bit (`RelayDeck.exe`):** available on the [Releases](https://github.com/alfavz/RelayDeck/releases/latest) page.

## Preview

![RelayDeck Desktop Preview](assets/screenshot-desktop.png)

## Features

- **Zero Console Windows:** runs `adb`, `gnirehtet`, and `scrcpy` in the background using Windows `CREATE_NO_WINDOW`. Logs are collected inside the **Log & Pengaturan** tab, and managed `scrcpy`/`gnirehtet` processes shut down cleanly when RelayDeck closes.
- **Frameless Desktop Window:** custom integrated titlebar with dark/light DWM support, rounded corners, and native edge resizing.
- **Live Device Telemetry:** battery temperature (`°C` with Cool/Warm/Hot indicator), battery level & charging state, and shared storage usage.
- **1-Click Mirror Presets (`scrcpy`):**
  - **Mode Adem (Reading):** `20 fps`, `1080p`, `2M`, phone screen off (`-S`), no audio.
  - **Mode Seimbang (Balanced):** `30 fps`, `1280p`, `4M`, phone screen off, audio enabled.
  - **Mode Full 60fps:** full resolution & frame rate with audio.
  - **Custom Preset:** configure FPS, max resolution, bitrate, screen-off, and audio toggles.
  - Switching presets while mirroring restarts only `scrcpy` without disconnecting `adb` or `gnirehtet`.
- **USB Reverse Tethering (`gnirehtet`):** 1-click start/stop with orphan process cleanup (prevents port `31416` conflicts / `os error 10048`), plus 1-click **Install `gnirehtet.apk`** with `--bypass-low-target-sdk-block` for Android 14+.
- **Wireless ADB:** 1-click `adb tcpip 5555` and Wi-Fi IP connection.
- **1-Click Screenshot:** saves PNG to `Downloads\RelayDeck\Screenshots` and copies it directly to the Windows clipboard (`Ctrl+V`).
- **Offline File Transfer & APK Installer:** drag-and-drop files from PC to Android (`/sdcard/Download`, `Pictures`, `Documents`, `Music`, `Movies`), browse & pull files from phone storage, and install `.apk` files directly.
- **Quick Text & URL Bridge:** open URLs in the phone browser, send ASCII text to the active phone input field, and keep local quick notes.

## Quick Start (Windows)

### Prerequisites
- Windows 10/11 64-bit (uses built-in Microsoft Edge WebView2 Runtime).
- Official [scrcpy](https://github.com/Genymobile/scrcpy/releases/latest) Windows package (includes `adb.exe` and `scrcpy.exe`).
- Optional for USB reverse tethering: official [gnirehtet (Rust Win64)](https://github.com/Genymobile/gnirehtet/releases).

### Setup
1. Extract `scrcpy` and `gnirehtet` into the same folder, then place `RelayDeck.exe` in that folder (or anywhere — RelayDeck auto-scans `Downloads\scrcpy*`).
2. Enable **USB Debugging** on Android. On newer Samsung devices, turn off **Auto Blocker** in *Security and privacy* if ADB commands are blocked.
3. Plug in your USB cable and launch `RelayDeck.exe`. If Windows SmartScreen appears for an unsigned binary, click **More info -> Run anyway**.

## Project Structure

- `cmd/relaydeck/` - Windows WebView2 entry point (`main_windows.go`), frameless Win32 controller (`window_windows.go`), icon resource (`rsrc_windows_amd64.syso`), and non-Windows dev runner (`main_other.go`).
- `internal/adb/` - Tool auto-discovery, battery/thermal/storage telemetry, `/sdcard` browser, push/pull, screenshot, APK installer, and ADB server control.
- `internal/runner/` - Console-free `scrcpy` & `gnirehtet` process supervisor and ring-buffer logs.
- `internal/clipboard/` - Native Windows clipboard (`CF_UNICODETEXT` and `CF_DIB`).
- `internal/config/` - Atomic local configuration and quick notes storage.
- `internal/server/` - Local HTTP API and embedded UI server.
- `ui/` - Embedded WebView2 frontend (vanilla HTML/CSS/JS).

## Build from Source

Requires Go 1.22+:

```bash
go test -v ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags="-s -w -H windowsgui" -o RelayDeck.exe ./cmd/relaydeck
```

## Upstream Credits & Contributors

RelayDeck is an independent desktop companion and does not claim official affiliation with upstream projects. Core device mirroring and USB reverse tethering rely on these open-source projects:

- **[Genymobile/scrcpy](https://github.com/Genymobile/scrcpy)** (Apache-2.0 License) — Android screen mirroring and `adb` tooling.
- **[Genymobile/gnirehtet](https://github.com/Genymobile/gnirehtet)** (Apache-2.0 License) — Reverse tethering over ADB.
- **[jchv/go-webview2](https://github.com/jchv/go-webview2)** (MIT License) — Go bindings for Microsoft Edge WebView2.
- **[akavel/rsrc](https://github.com/akavel/rsrc)** (MIT License) — Windows `.syso` icon resource embedding.

See [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt) for full license attributions.
