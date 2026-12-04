#!/bin/sh
set -eu

printf '%s\n' 'GLINET_REALITY_NATIVE_UI_V1' '[firmware]'
if [ -r /etc/glversion ]; then
    head -n 1 /etc/glversion
fi

printf '%s\n' '[native_ui_packages]'
for package in gl-sdk4-ui-core gl-oui-rpc gl-sdk4-ui-vpndashboard gl-sdk4-ui-vpn-client gl-sdk4-vpn-client; do
    opkg status "$package" | awk '/^(Package|Version|Architecture|License): / { print }'
done

printf '%s\n' '[native_asset_fingerprints]'
for path in /www/js/app.*.js.gz /www/theme/base.css /www/theme/*/index.css.gz \
    /www/views/gl-sdk4-ui-vpndashboard.common.js.gz /www/views/gl-sdk4-ui-vpn-client.common.js.gz \
    /usr/share/oui/menu.d/vpndashboard.json /usr/share/oui/menu.d/vpn-client.json \
    /usr/lib/oui-httpd/rpc/ui /usr/lib/oui-httpd/rpc/vpn-client /usr/bin/setup_instance_via.lua; do
    if [ -f "$path" ]; then
        sha256sum "$path"
    fi
done

printf '%s\n' 'GLINET_REALITY_NATIVE_UI_END'
