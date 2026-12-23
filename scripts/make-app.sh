#!/usr/bin/env bash
# Assemble Agent Whisper.app from a built whisper binary.
#
# Usage:
#   scripts/make-app.sh --bin PATH --version 0.13.0 --out DIR
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BIN=""
VERSION=""
OUT=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bin) BIN="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --out) OUT="$2"; shift 2 ;;
    *) echo "unknown arg: $1" >&2; exit 1 ;;
  esac
done

if [[ -z "$BIN" || -z "$VERSION" || -z "$OUT" ]]; then
  echo "usage: $0 --bin PATH --version VER --out DIR" >&2
  exit 1
fi
if [[ ! -x "$BIN" ]]; then
  echo "missing executable $BIN" >&2
  exit 1
fi
if [[ ! -f "$ROOT/packaging/AppIcon.icns" ]]; then
  echo "missing packaging/AppIcon.icns; run scripts/generate-icon.sh" >&2
  exit 1
fi

APP="$OUT/Agent Whisper.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BIN" "$APP/Contents/MacOS/whisper"
chmod 755 "$APP/Contents/MacOS/whisper"
cp "$ROOT/packaging/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"
sed "s/__VERSION__/${VERSION}/g" "$ROOT/packaging/Info.plist" > "$APP/Contents/Info.plist"
echo "wrote $APP"
