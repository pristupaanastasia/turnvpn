#!/usr/bin/env bash
# build-desktop.sh — build the macOS HolubVPN desktop app and its privileged helper.
#
# The GUI (desktop/, Wails) runs as the user; the actual tunnel runs in the
# turnvpn-desktop CLI as root (it creates a utun and edits routes). This builds both
# and drops the helper into the app bundle's Resources so the GUI finds it (see
# App.binary in desktop/app.go), launching it once under a macOS admin prompt.
#
#   scripts/build-desktop.sh            # production .app
#   scripts/build-desktop.sh -debug     # pass-through flags go to `wails build`
#
# Requires the Wails CLI (go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.1).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WAILS="$(go env GOPATH)/bin/wails"
[ -x "$WAILS" ] || { echo "wails CLI not found at $WAILS — go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.1"; exit 1; }

echo "==> building GUI app (Wails)"
( cd "$ROOT/desktop" && GOFLAGS=-mod=mod "$WAILS" build "$@" )

APP="$ROOT/desktop/build/bin/HolubVPN.app"
RES="$APP/Contents/Resources"
[ -d "$APP" ] || { echo "app bundle not found: $APP"; exit 1; }

echo "==> building privileged helper (turnvpn-desktop) into the bundle"
mkdir -p "$RES"
( cd "$ROOT" && go build -o "$RES/turnvpn-desktop" ./cmd/desktop )

# Also install the helper on PATH for manual/CLI use.
go build -o "$(go env GOPATH)/bin/turnvpn-desktop" "$ROOT/cmd/desktop"

echo "==> done"
echo "    app:    $APP"
echo "    helper: $RES/turnvpn-desktop  (and $(go env GOPATH)/bin/turnvpn-desktop)"
echo "    run:    open '$APP'"
