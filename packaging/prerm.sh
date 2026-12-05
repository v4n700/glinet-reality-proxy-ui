#!/bin/sh
set -e

[ "${IPKG_INSTROOT:-/}" = / ] || exit 0
init=/etc/init.d/glinet-reality-subscriptions
if [ -x "$init" ]; then
    if "$init" running; then
        "$init" stop
    fi
    marker=/var/run/glinet-reality/active-lease
    attempts=15
    while [ -e "$marker" ]; do
        read -r work < "$marker" || exit 1
        case "$work" in
            /tmp/glinet-reality-policy.[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f])
                if [ ! -e "$work" ] && [ ! -L "$work" ]; then
                    rm -f -- "$marker"
                    break
                fi ;;
            *) exit 1 ;;
        esac
        attempts=$((attempts - 1))
        if [ "$attempts" -le 0 ]; then
            printf '%s\n' 'REALITY trial cleanup is still pending. Retry after the rollback timer expires.' >&2
            exit 1
        fi
        sleep 1
    done
    if [ "${1:-}" = remove ] && [ "${PKG_UPGRADE:-}" != 1 ]; then
        /usr/libexec/glinet-reality/reality-subscriptions release-protection
        /etc/init.d/glinet-reality-protection disable
        "$init" disable
        rm -f -- /etc/glinet-reality/.owned-by-glinet-reality
    fi
fi
