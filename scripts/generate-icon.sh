#!/usr/bin/env bash
# Regenerate packaging/AppIcon.icns and PNG masters from the SVG themes.
# Default Dock icon is the Ghost theme. Simple is kept as an alternate master.
set -euo pipefail

cd "$(dirname "$0")/.."

render() {
  local svg="$1" size="$2" out="$3"
  if command -v rsvg-convert >/dev/null 2>&1; then
    rsvg-convert -w "$size" -h "$size" "$svg" -o "$out"
    return
  fi
  echo "rsvg-convert not found. Install with: brew install librsvg" >&2
  exit 1
}

command -v iconutil >/dev/null || {
  echo "iconutil is required" >&2
  exit 1
}

mkdir -p packaging
render packaging/icon-ghost.svg 1024 packaging/icon-ghost.png
render packaging/icon-simple.svg 1024 packaging/icon-simple.png

ICONSET="packaging/AppIcon.iconset"
rm -rf "$ICONSET" && mkdir -p "$ICONSET"
for spec in "16:icon_16x16" "32:icon_16x16@2x" "32:icon_32x32" "64:icon_32x32@2x" \
  "128:icon_128x128" "256:icon_128x128@2x" "256:icon_256x256" "512:icon_256x256@2x" \
  "512:icon_512x512" "1024:icon_512x512@2x"; do
  size="${spec%%:*}"; name="${spec#*:}"
  render packaging/icon-ghost.svg "$size" "$ICONSET/${name}.png"
done
iconutil -c icns "$ICONSET" -o packaging/AppIcon.icns
rm -rf "$ICONSET"
cp packaging/icon-ghost.png internal/desktop/icon-ghost.png

echo "Wrote packaging/icon-ghost.png, packaging/icon-simple.png, packaging/AppIcon.icns"
