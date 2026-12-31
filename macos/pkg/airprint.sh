#!/bin/bash
# Announce the shared queue as an AirPrint printer so iPhones and iPads list it.
# CUPS shares the queue itself but does not add the "_universal" record iOS looks for.
# iPhones only list printers that offer image/urf; urftocapt converts it.
set -u
Q="$(cat /Library/Printers/captdriver/queue 2>/dev/null)"
[ -n "$Q" ] || exit 1
UUID="$(ipptool -tv -T 20 "ipp://localhost:631/printers/$Q" get-printer-attributes.test 2>/dev/null \
  | sed -n 's/.*printer-uuid (uri) = urn:uuid://p' | head -1)"
[ -n "$UUID" ] || exit 1   # launchd tries again
exec /usr/bin/dns-sd -R "Canon LBP2900 @ $(scutil --get ComputerName)" _ipp._tcp,_universal local 631 \
  txtvers=1 qtotal=1 "rp=printers/$Q" "ty=Canon LBP2900" "product=(LBP2900)" \
  "pdl=application/pdf,image/jpeg,image/png,image/urf" \
  "URF=W8,SRGB24,CP1,RS600" Color=F Duplex=F Copies=T kind=document PaperMax=legal-A4 \
  air=none "UUID=$UUID"
