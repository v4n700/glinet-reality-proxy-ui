#!/bin/sh
set -e

[ "${IPKG_INSTROOT:-/}" = / ] || exit 0
[ "${1:-}" = remove ] && [ "${PKG_UPGRADE:-}" != 1 ] || exit 0
runtime=/var/run/glinet-reality
if [ -d "$runtime" ] && [ ! -L "$runtime" ]; then
    if [ -S "$runtime/panel.sock" ] && [ ! -L "$runtime/panel.sock" ]; then
        rm -- "$runtime/panel.sock"
    fi
    rmdir "$runtime"
fi
