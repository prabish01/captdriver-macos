#!/bin/bash
# Remove captdriver and its print queue from macOS.   sudo bash macos/uninstall.sh
[ "$(id -u)" -eq 0 ] || { echo "Run with sudo: sudo bash $0"; exit 1; }
QUEUE="${QUEUE:-Canon_LBP2900_captdriver}"
lpadmin -x "$QUEUE" 2>/dev/null || true
rm -rf /Library/Printers/captdriver
echo "Removed $QUEUE and /Library/Printers/captdriver."
