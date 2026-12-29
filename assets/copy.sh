#!/bin/sh
set -eu
out=../internal/web/static
mkdir -p "$out/fonts"
cp node_modules/htmx.org/dist/htmx.min.js "$out/htmx.min.js"
cp node_modules/htmx-ext-sse/dist/sse.min.js "$out/htmx-ext-sse.min.js"
cp node_modules/@xterm/xterm/css/xterm.css "$out/xterm.css"
cp screen.html "$out/screen.html"
mkdir -p "$out/novnc"
{
	echo "noVNC 1.7.0, bundled unmodified into screen.js from https://github.com/novnc/noVNC/releases/tag/v1.7.0 (npm @novnc/novnc 1.7.0)."
	echo
	cat node_modules/@novnc/novnc/LICENSE.txt
	echo
	echo "noVNC's vendored pako, bundled with it:"
	cat node_modules/@novnc/novnc/vendor/pako/LICENSE
} >"$out/novnc/LICENSE.txt"
for f in figtree bricolage-grotesque jetbrains-mono; do
	cp "node_modules/@fontsource-variable/$f/files/$f-latin-wght-normal.woff2" "$out/fonts/"
done
