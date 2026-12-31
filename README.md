# Canon LBP2900 / LBP3000 for Mac

Print from a modern Mac, and share the printer with phones and laptops on the same Wi-Fi.

## [Download the installer](https://github.com/prabish01/captdriver-macos/releases/latest/download/LBP2900-Setup.pkg)

1. **Download** the file above and **double-click** it.
2. If macOS blocks it, open **System Settings > Privacy & Security**, scroll down and click **Open Anyway**.
   This appears because the installer is not signed with a paid Apple Developer certificate.
3. Click through the installer and enter your Mac password.
4. Plug in the printer, switch it on, and print. Choose **Canon LBP2900**.

You don't need Xcode or Terminal. Needs macOS 11 or later, on Apple Silicon or Intel.

### Print from other devices

They must be on the same Wi-Fi, and the Mac must be on and awake.

- **iPhone / iPad:** Share > Print > **Canon LBP2900**
- **Another Mac:** System Settings > Printers & Scanners > Add Printer

The installer turns this sharing on, so anyone on the same network can print to it. To stop, turn off
Printer Sharing in **System Settings > General > Sharing**.

### More

- [Remove it, fix problems, or build it yourself](macos/README.md)
- Free and open source (GPL v3), based on [captdriver](https://github.com/mounaiban/captdriver).
  Unofficial; not made or endorsed by Canon Inc.

Everything below is the original captdriver README.

---

# captdriver - alternative driver for Canon CAPT printers

**Captdriver an alternative driver for Canon laser printers**
that only support the proprietary CAPT communications protocol
and associated data stream formats.

It aims to be a portable and reliable driver that can extend the
service life of existing CAPT-only printers by extending support
to more platforms and newer operating systems.

## Installation and Information

Please check the [Captdriver Wiki](https://github.com/mounaiban/captdriver/wiki)
for a list of [supported devices](https://github.com/mounaiban/captdriver/wiki#supported-devices),
[installation instructions](https://github.com/mounaiban/captdriver/wiki/Building-and-Installing-captdriver%3A-A-Unified-Guide),
project status, technical information and links to more resources.

## Legal Information

Captdriver is Free Software, licensed under the [terms and conditions](https://www.gnu.org/licenses/gpl-3.0.html)
of the [GNU General Public License, Version 3](https://choosealicense.com/licenses/gpl-3.0/)

This is unofficial software not endorsed or authorised by Canon Inc.
and/or its affiliates.
