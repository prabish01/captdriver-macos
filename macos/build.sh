#!/bin/bash
# Build captdriver on macOS as a universal binary (Apple Silicon + Intel).
# Needs: Xcode Command Line Tools (xcode-select --install) and
#        autoconf + automake (brew install autoconf automake).
set -euo pipefail
cd "$(dirname "$0")/.."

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

echo
echo "Built: src/rastertocapt"
file src/rastertocapt
echo "PPDs:  $(ls ppd)"
echo
echo "Next:  sudo bash macos/install.sh"
