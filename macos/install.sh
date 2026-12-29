#!/bin/bash
# Install captdriver on macOS and add a print queue for a USB Canon LBP2900/LBP3000.
#
#   sudo bash macos/install.sh            # auto-detects; works with any unit of that model
#   sudo bash macos/install.sh "usb://Canon/LBP2900?serial=XXXX"   # use only this unit
#
# The filter goes to /Library/Printers/captdriver because /usr/libexec/cups/filter
# is protected by System Integrity Protection. The PPD points at it by absolute path.
set -euo pipefail

[ "$(id -u)" -eq 0 ] || { echo "Run with sudo: sudo bash $0"; exit 1; }

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST=/Library/Printers/captdriver
QUEUE="${QUEUE:-Canon_LBP2900_captdriver}"

BIN="$ROOT/src/rastertocapt"
[ -x "$BIN" ] || { echo "No driver binary at $BIN. Run: bash macos/build.sh"; exit 1; }

# Pick the printer
URI="${1:-}"
if [ -z "$URI" ]; then
  found=()
  while IFS= read -r line; do found+=("$line"); done < <(lpinfo -v 2>/dev/null | awk '/usb:\/\/Canon\/LBP(2900|3000)/{print $2}')
  if [ "${#found[@]}" -eq 0 ]; then
    echo "No USB Canon LBP2900/LBP3000 found. Plug it in, switch it on, and try again."
    exit 1
  elif [ "${#found[@]}" -gt 1 ]; then
    echo "Several printers found; run again with one of these as the argument:"
    printf '  %s\n' "${found[@]}"
    exit 1
  fi
  # Drop the serial number so the queue works with any unit of the same model
  # (e.g. one at home and one at the office), not just the one plugged in now.
  URI="${found[0]%%\?*}"
fi
echo "Printer: $URI"

PPD_SRC="$ROOT/ppd/CanonLBP-2900-3000.ppd"
[ -f "$PPD_SRC" ] || { echo "Missing $PPD_SRC. Run: bash macos/build.sh"; exit 1; }

mkdir -p "$DEST"
cp "$BIN" "$DEST/rastertocapt"
sed 's#^\*cupsFilter: "application/vnd.cups-raster 1 rastertocapt"#*cupsFilter: "application/vnd.cups-raster 1 '"$DEST"'/rastertocapt"#' \
  "$PPD_SRC" > "$DEST/CanonLBP-2900-3000.ppd"
chown -R root:wheel "$DEST"
chmod 755 "$DEST" "$DEST/rastertocapt"
chmod 644 "$DEST/CanonLBP-2900-3000.ppd"
xattr -c "$DEST/rastertocapt" 2>/dev/null || true

lpadmin -p "$QUEUE" -v "$URI" -P "$DEST/CanonLBP-2900-3000.ppd" -E \
  -o media=A4 -o printer-error-policy=abort-job
echo "Added print queue: $QUEUE"

# Canon's own CAPT software keeps the USB printer open and blocks this driver.
if pgrep -f "captmon|Canon CAPT BackGrounder" >/dev/null 2>&1; then
  cat <<'MSG'

WARNING: Canon's CAPT driver software is running and will block printing
(jobs hang at "Sending data to printer"). Stop it for this login session with:

  launchctl bootout gui/$(id -u)/jp.co.canon.CUPSCAPT2.BackGrounder
  pkill -f "Canon/CUPSCAPT2"; pkill -f captmon

or uninstall Canon's CAPT driver to stop it permanently.
MSG
fi

echo
echo "Test print:  lp -d $QUEUE -o media=A4 /path/to/any.pdf"
