#!/bin/bash
# Remove captdriver and its print queue from macOS.   sudo bash macos/uninstall.sh
[ "$(id -u)" -eq 0 ] || { echo "Run with sudo: sudo bash $0"; exit 1; }
DEST=/Library/Printers/captdriver
LABEL=io.github.captdriver-macos.airprint
QUEUE="${QUEUE:-$(cat "$DEST/queue" 2>/dev/null || echo Canon_LBP2900_captdriver)}"
launchctl bootout "system/$LABEL" 2>/dev/null || true
rm -f "/Library/LaunchDaemons/$LABEL.plist"
lpadmin -x "$QUEUE" 2>/dev/null || true
rm -rf "$DEST"
pkgutil --forget io.github.captdriver-macos >/dev/null 2>&1 || true
echo "Removed $QUEUE and $DEST."
echo "Printer Sharing was left as it is; change it in System Settings > General > Sharing."
