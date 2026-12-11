#!/bin/sh
# SPDX-License-Identifier: GPL-3.0-or-later

# Symbolizes guest addresses against the firmware's shared cache: scripts/sym.sh ADDR...
# IDROID_CACHE is the cache file (another phone's than the iPhone 14's, docs/duo.md).
C="${IDROID_CACHE:-$(dirname "$0")/../work/fw/24B156-iPhone14,7/24B156__iPhone14,7/dyld_shared_cache_arm64e}"
for a in "$@"; do printf '%s ' "$a"; ipsw dyld a2s "$C" "$a" 2>/dev/null | tail -1; done
