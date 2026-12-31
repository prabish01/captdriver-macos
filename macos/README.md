# captdriver on macOS

Print to a **Canon LBP2900 / LBP3000** (CAPT-only USB laser printers) from a modern Mac,
including **Apple Silicon** and recent macOS releases that Canon's own CAPT driver no longer supports.

Tested: **Canon LBP2900** over USB on an **Apple Silicon Mac running macOS 26**.
Intel Macs and other macOS versions should work (the build is universal) but are untested;
reports are welcome.

## What was changed for macOS

Fixes to the upstream source:

1. **`src/std.h`**: defines `_DARWIN_C_SOURCE` on Apple platforms. With only
   `_POSIX_C_SOURCE`, the macOS SDK hides BSD types (`u_int`, `u_char`, ...) that the
   CUPS headers need, so the build failed.
2. **`src/capt-status.c`**: the status buffer in `download_status()` is now `static`.
   Short `CHKSTATUS` replies (8 bytes) leave the page-counter fields to whatever was in the
   buffer before. On Linux that happened to be the previous full status reply; on macOS it
   was stack garbage, so `CAPT_FIRE` was sent for page 0 and every job hung at
   "Sending data to printer".

3. **`src/screen.c`**: full-page photos came out cut off or tiled. macOS draws greys as random
   dots that barely compress, so a photo page needed 2-3 MB and the printer only has 2 MB. Pages
   over 1.4 MB now get their photo areas redrawn with a regular dot pattern, which fits. Text and
   smaller pages are unchanged.

4. **`src/urftocapt.c`**: iPhones only list printers that offer Apple raster (`image/urf`), which
   the macOS filters cannot read. This filter converts it.

Plus `macos/build.sh`, `macos/install.sh` and `macos/uninstall.sh`.

## One-click installer

`bash macos/build.sh && bash macos/make-pkg.sh` builds `dist/LBP2900-Setup.pkg`. Opening it installs
the driver, adds the printer, shares it on the local network and announces it to iPhone and iPad
(AirPrint). Anyone on the same network can then print to it. The Mac must be on and awake.

The package is unsigned unless `SIGN_ID` is set, so macOS warns about it on other Macs.

## Install from the command line

You need the Xcode Command Line Tools and Homebrew.

```sh
xcode-select --install          # if you don't have it yet
brew install autoconf automake

git clone https://github.com/prabish01/captdriver-macos.git
cd captdriver-macos
bash macos/build.sh             # builds a universal (arm64 + x86_64) driver
```

Plug in the printer, switch it on, then:

```sh
sudo bash macos/install.sh
```

This copies the driver to `/Library/Printers/captdriver` (the normal CUPS filter folder is
protected by System Integrity Protection), finds the USB printer and adds a print queue named
`Canon_LBP2900_captdriver`. The queue is not tied to a serial number, so it uses whichever unit
of that model is plugged in, for example one at home and one at the office.

If more than one printer is plugged in, the installer lists them so you can pass the one you want.
A queue added with a serial number only prints to that unit:

```sh
sudo bash macos/install.sh "usb://Canon/LBP2900?serial=..."
```

Print from any app, or:

```sh
lp -d Canon_LBP2900_captdriver -o media=A4 file.pdf
```

## If Canon's CAPT driver is installed

Canon's CAPT software (`Canon CAPT BackGrounder`, `captmon...`) keeps the USB printer open
and blocks this driver: jobs stay at "Sending data to printer". The installer warns you if it
is running. Stop it for the current login session:

```sh
launchctl bootout gui/$(id -u)/jp.co.canon.CUPSCAPT2.BackGrounder
pkill -f "Canon/CUPSCAPT2"; pkill -f captmon
```

It starts again at the next login. Uninstalling Canon's CAPT driver stops it for good.

## Troubleshooting

Turn on CUPS debug logging, print again, and read the `CAPT:` lines:

```sh
sudo cupsctl --debug-logging
grep -a "CAPT:" /var/log/cups/error_log | tail -50
sudo cupsctl --no-debug-logging   # when done
```

## Uninstall

```sh
sudo bash macos/uninstall.sh
```

If you used the one-click installer:

```sh
sudo bash /Library/Printers/captdriver/uninstall.sh
```

## Credits and license

This is captdriver by Alexey Galakhov and contributors, maintained by
[mounaiban](https://github.com/mounaiban/captdriver). Original:
[agalakhov/captdriver](https://github.com/agalakhov/captdriver).
Only the macOS fixes and scripts above are new.

Licensed under the GNU General Public License v3, same as the original. See `COPYING`.
Unofficial software, not endorsed by Canon Inc.
