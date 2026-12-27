#!/usr/bin/env bash
# Renders the PNG icons from the SVG sources (needs rsvg-convert, from librsvg).
set -euo pipefail
cd "$(dirname "$0")/.."
r() { rsvg-convert -w "$2" -h "$2" "$1" -o "$3"; }
r web/icons/icon.svg 192 web/icons/icon-192.png
r web/icons/icon.svg 512 web/icons/icon-512.png
r assets/icon-full.svg 512 web/icons/maskable-512.png
r assets/icon-full.svg 180 web/icons/apple-touch-icon.png
r assets/badge.svg 96 web/icons/badge-96.png
r web/icons/icon.svg 1024 assets/icon-1024.png
echo "icons rendered"
