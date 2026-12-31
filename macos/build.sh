#!/bin/bash
# Build captdriver on macOS as a universal binary (Apple Silicon + Intel).
# Needs: Xcode Command Line Tools (xcode-select --install) and
#        autoconf + automake (brew install autoconf automake).
set -euo pipefail
cd "$(dirname "$0")/.."
export MACOSX_DEPLOYMENT_TARGET="${MACOSX_DEPLOYMENT_TARGET:-11.0}"   # run on older macOS too

for tool in autoconf automake aclocal; do
  command -v "$tool" >/dev/null || { echo "Missing $tool. Install with: brew install autoconf automake"; exit 1; }
done

aclocal
autoconf
automake --add-missing
./configure --disable-dependency-tracking CFLAGS="-O2 -arch arm64 -arch x86_64"
make clean >/dev/null 2>&1 || true
make
make ppd
cc -std=c99 -O2 -Wall -Wextra -arch arm64 -arch x86_64 -DDRIVER_DIR='"/Library/Printers/captdriver"' \
  -o src/urftocapt src/urftocapt.c -lz

echo
echo "Built: src/rastertocapt"
file src/rastertocapt
echo "PPDs:  $(ls ppd)"
echo
echo "Next:  sudo bash macos/install.sh"
