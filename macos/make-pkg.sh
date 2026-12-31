#!/bin/bash
# Build the one-click installer: dist/LBP2900-Setup.pkg   (run macos/build.sh first)
#   SIGN_ID="Developer ID Installer: ..." bash macos/make-pkg.sh   # signed
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; VERSION="${VERSION:-1.0.2}"
BIN="$ROOT/src/rastertocapt"; PPD="$ROOT/ppd/CanonLBP-2900-3000.ppd"
[ -x "$BIN" ] && [ -x "$ROOT/src/urftocapt" ] && [ -f "$PPD" ] || { echo "Run first: bash macos/build.sh"; exit 1; }
W="$(mktemp -d)"; trap 'rm -rf "$W"' EXIT
D="$W/root/Library/Printers/captdriver"; mkdir -p "$D" "$W/root/Library/LaunchDaemons" "$W/res" "$ROOT/dist"
# Cost 50: must stay above 1, or CUPS sends every PDF through urftocapt too.
install -m 755 "$BIN" "$ROOT/src/urftocapt" "$D/"
sed 's#^\*cupsFilter: "application/vnd.cups-raster 1 rastertocapt"#*cupsFilter: "application/vnd.cups-raster 1 /Library/Printers/captdriver/rastertocapt"\n*cupsFilter: "image/urf 50 /Library/Printers/captdriver/urftocapt"#' "$PPD" > "$D/CanonLBP-2900-3000.ppd"
[ "$(grep -c '^\*cupsFilter: .*captdriver/' "$D/CanonLBP-2900-3000.ppd")" = 2 ]
install -m 755 "$ROOT/macos/pkg/airprint.sh" "$ROOT/macos/uninstall.sh" "$D/"
install -m 644 "$ROOT/COPYING" "$D/COPYING"; chmod 644 "$D/CanonLBP-2900-3000.ppd"
install -m 644 "$ROOT/macos/pkg/io.github.captdriver-macos.airprint.plist" "$W/root/Library/LaunchDaemons/"
xattr -cr "$W/root"
codesign --force --sign - "$D/rastertocapt" "$D/urftocapt"   # Apple Silicon will not run unsigned code
cp "$ROOT"/macos/pkg/resources/*.html "$W/res/"; cp "$ROOT/COPYING" "$W/res/COPYING.txt"
chmod 755 "$ROOT/macos/pkg/scripts/postinstall"
pkgbuild --root "$W/root" --scripts "$ROOT/macos/pkg/scripts" --identifier io.github.captdriver-macos \
  --version "$VERSION" --ownership recommended --install-location / "$W/component.pkg"
productbuild --distribution "$ROOT/macos/pkg/distribution.xml" --package-path "$W" --resources "$W/res" \
  ${SIGN_ID:+--sign "$SIGN_ID"} "$ROOT/dist/LBP2900-Setup.pkg"
echo "Built: $ROOT/dist/LBP2900-Setup.pkg"
