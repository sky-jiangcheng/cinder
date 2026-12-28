#!/usr/bin/env bash
# Stage Cinder's DSH plugin bundle into a desktop install layout (ADR-0083).
#
# Why this script exists. `agentinit` registers DSH by writing an absolute path
# into `~/.dsh/profiles/<profile>/cordis.patch.yml`. Before distribution, that
# path only existed inside a source checkout, so installed users (Homebrew
# Cask, Scoop, DMG, zip, tarball) had to set REPOTORY_DSH_PLUGIN_DIR by hand
# and could not use "Connect AI clients" in one click. Bundling the plugin with
# the desktop app removes the source-checkout dependency while keeping the
# single source of truth: the staged files are copied verbatim from
# `dsh-plugin-repotory/`, never regenerated.
#
# Usage:
#   scripts/stage-dsh-bundle.sh macos   <path/to/Cinder.app>
#   scripts/stage-dsh-bundle.sh linux   <dir containing the cinder binary>
#   scripts/stage-dsh-bundle.sh windows <dir containing cinder.exe>
#
# Layout:
#   macOS   <app>/Contents/Resources/dsh-plugin-repotory/  (plain TS/JSON/YAML)
#           <app>/Contents/MacOS/cinder-server             (signed by sign-macos.sh)
#   others  <dir>/dsh-plugin-repotory/
#           <dir>/cinder-server[.exe]
#
# The server binary is bundled too: the plugin auto-discovers it relative to
# its own entry and spawns it on demand, so DSH's three tools work without
# REPOTORY_SERVER_BIN. macOS puts it in Contents/MacOS on purpose —
# scripts/sign-macos.sh signs every Mach-O in that directory, whereas nested
# executables under Contents/Resources would break `codesign --deep --strict`.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PLATFORM="${1:-}"
TARGET="${2:-}"

case "$PLATFORM" in
  macos|linux|windows) ;;
  *) echo "usage: $0 <macos|linux|windows> <target>" >&2; exit 2 ;;
esac
if [ -z "$TARGET" ] || [ ! -d "$TARGET" ]; then
  echo "error: target directory does not exist: $TARGET" >&2
  exit 1
fi

SRC="$ROOT/dsh-plugin-repotory"
if [ ! -f "$SRC/src/index.ts" ]; then
  echo "error: missing $SRC/src/index.ts — cannot stage DSH plugin" >&2
  exit 1
fi

if [ "$PLATFORM" = "macos" ]; then
  if [ ! -d "$TARGET/Contents" ]; then
    echo "error: $TARGET is not a macOS .app bundle (missing Contents/)" >&2
    exit 1
  fi
  PLUGIN_DIR="$TARGET/Contents/Resources/dsh-plugin-repotory"
  SERVER_DST="$TARGET/Contents/MacOS/cinder-server"
else
  PLUGIN_DIR="$TARGET/dsh-plugin-repotory"
  SERVER_DST="$TARGET/cinder-server"
  if [ "$PLATFORM" = "windows" ]; then
    SERVER_DST="$TARGET/cinder-server.exe"
  fi
fi

# Copy only the files DSH needs to load the plugin. No node_modules: dsh
# resolves @deepseek-ai/* from its own runtime (the checked-out plugin has
# never needed a local install to run).
rm -rf "$PLUGIN_DIR"
mkdir -p "$PLUGIN_DIR/src"
cp "$SRC/src/index.ts" "$PLUGIN_DIR/src/index.ts"
cp "$SRC/package.json" "$PLUGIN_DIR/package.json"
cp "$SRC/cordis.yml" "$PLUGIN_DIR/cordis.yml"

SERVER_SRC="$ROOT/build/server/cinder-server"
if [ "$PLATFORM" = "windows" ]; then
  SERVER_SRC="$ROOT/build/server/cinder-server.exe"
fi
if [ ! -f "$SERVER_SRC" ]; then
  echo "error: missing $SERVER_SRC — build the headless server before staging" >&2
  exit 1
fi
cp "$SERVER_SRC" "$SERVER_DST"
chmod 755 "$SERVER_DST" 2>/dev/null || true

echo "staged DSH bundle into $TARGET"
echo "  plugin: $PLUGIN_DIR/src/index.ts"
echo "  server: $SERVER_DST"
