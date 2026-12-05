#!/bin/sh
set -e

[ "${IPKG_INSTROOT:-/}" = / ] || exit 0
[ "${1:-}" = remove ] && [ "${PKG_UPGRADE:-}" != 1 ] || exit 0
runtime=/var/run/glinet-reality
if [ -d "$runtime" ] && [ ! -L "$runtime" ]; then
    for socket in "$runtime/admin-panel.sock" "$runtime/panel.sock"; do
        if [ -S "$socket" ] && [ ! -L "$socket" ]; then rm -- "$socket"; fi
    done
    rmdir "$runtime"
fi
