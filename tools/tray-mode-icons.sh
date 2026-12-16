#!/bin/sh
# Renders the GUI's mode icons as PNG masks for the tray menu, which takes
# bitmaps only (fyne.io/systray sends a menu item's icon as icon-data).
#   sh tools/tray-mode-icons.sh OUT_DIR    (go generate ./cmd/acer-tray runs it)
# The source is gui/frontend/src/icons.ts: profileIcon names each mode's icon
# and ICON_PATHS holds its paths. Writes OUT_DIR/<profile>.png, white strokes
# on transparent, 32 px (a 16 px menu icon at scale 2); acer-tray paints them
# in the colours of the menu's text. Needs rsvg-convert (librsvg).
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
ICONS_TS="$ROOT_DIR/gui/frontend/src/icons.ts"
out_dir=${1:?usage: tray-mode-icons.sh OUT_DIR}
mkdir -p "$out_dir"

# "profile icon" lines from the pairs of profileIcon ('low-power': 'leaf', quiet: 'moon', …)
pairs=$(sed -n '/^export const profileIcon/,/^}/p' "$ICONS_TS" |
  grep -o "'\{0,1\}[a-z-]*'\{0,1\}: '[a-z]*'" | tr -d "'" | sed 's/: / /')
[ -n "$pairs" ] || { echo "no profileIcon in $ICONS_TS" >&2; exit 1; }

echo "$pairs" | while read -r profile icon_name; do
  paths=$(sed -n "s/^  $icon_name: '\(.*\)',\$/\1/p" "$ICONS_TS")
  [ -n "$paths" ] || { echo "no icon $icon_name in $ICONS_TS" >&2; exit 1; }
  # the GUI draws them at 1.8; 2 keeps the strokes visible at 16 px
  printf '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">%s</svg>\n' "$paths" |
    rsvg-convert -w 32 -h 32 -o "$out_dir/$profile.png"
  echo "$out_dir/$profile.png ($icon_name)"
done
