#!/bin/sh
set -e

[ "${IPKG_INSTROOT:-/}" = / ] || exit 0

umask 077
state=/etc/glinet-reality
[ ! -L "$state" ]
mkdir -p "$state"
chmod 0700 "$state"
init=/etc/init.d/glinet-reality-subscriptions
protection=/etc/init.d/glinet-reality-protection
if [ ! -f "$state/.owned-by-glinet-reality" ]; then
    "$init" enable
    : > "$state/.owned-by-glinet-reality"
fi
if "$init" enabled; then
    "$protection" enable
    "$protection" start
    "$init" start
fi
