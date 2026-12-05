#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
exec 2>/dev/null
requested_port=$1
requested_mode=${2:-cli}
requested_upgrade_from=${4:-}

fail() {
    printf 'ERROR %s\n' "$1"
    exit 1
}

network_config() {
    sha256sum /etc/config/network /etc/config/firewall /etc/config/dhcp /etc/config/route_policy
    ip -4 rule show
    ip -6 rule show
}

printf 'REALITY_PACKAGE_PREFLIGHT_V1\n'
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || fail model
[ "$(cat /etc/glversion)" = 4.11.3 ] || fail firmware
[ "$(uname -m)" = aarch64 ] || fail architecture
for command in usign opkg sha256sum cmp tar gzip timeout lua ip; do
    command -v "$command" >/dev/null || fail "command-$command"
done
grep -Eq '^[[:space:]]*option[[:space:]]+check_signature([[:space:]]|$)' /etc/opkg.conf || fail signature-policy
baseline=$(network_config) || fail network-check

scratch=$(mktemp -d /tmp/glinet-reality-package.XXXXXX) || fail workspace
server=
cleanup() {
    if [ -n "$server" ]; then
        kill "$server" 2>/dev/null || :
        wait "$server" 2>/dev/null || :
    fi
    case "$scratch" in
        /tmp/glinet-reality-package.*) rm -rf -- "$scratch" ;;
    esac
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
tar -xf - -C "$scratch" || fail upload

cd "$scratch"
set -- reality-*.pub
[ "$#" -eq 1 ] && [ -f "$1" ] || fail public-key
key=$1
usign -q -V -m Packages -p "$key" -x Packages.sig || fail signature
if [ -e provenance.json ] || [ -e provenance.json.sig ]; then
    [ -f provenance.json ] && [ -f provenance.json.sig ] || fail provenance-files
    usign -q -V -m provenance.json -p "$key" -x provenance.json.sig || fail provenance-signature
fi
gzip -cd Packages.gz | cmp - Packages || fail index
sha256sum -c SHA256SUMS >/dev/null || fail checksum
printf 'PASS signed-index\n'

cp Packages changed
printf '\nchanged\n' >> changed
if usign -q -V -m changed -p "$key" -x Packages.sig; then
    fail modified-index
fi
printf 'PASS modified-index-rejected\n'

set -- glinet-reality-xray_*.ipk
[ "$#" -eq 1 ] && [ -f "$1" ] || fail core-package
mkdir control files state
core=./usr/libexec/glinet-reality/xray
tar -xzOf "$1" ./data.tar.gz | tar -xzf - -C files "$core" || fail core-data
[ -x "files/$core" ] || fail core-executable
timeout 10 "files/$core" version > core-version || fail core-version
grep -q '^Xray ' core-version || fail core-version
printf 'PASS arm64-xray-version\n'

set -- glinet-reality-plugin_*.ipk
[ "$#" -eq 1 ] && [ -f "$1" ] || fail package
tar -xzOf "$1" ./control.tar.gz | tar -xzf - -C control || fail control
tar -xzOf "$1" ./data.tar.gz | tar -xzf - -C files || fail data
sh control/preinst || fail package-guard
[ -f files/usr/share/oui/menu.d/glinet-reality.json ] || fail menu
rpc_object=$(gzip -cd files/www/views/gl-sdk4-ui-glinet-reality.common.js.gz |
    sed -n "s/^[[:space:]]*const rpcObject = '\(glinet-reality-[0-9a-f]*\)';$/\1/p")
if [ -n "$rpc_object" ]; then
    printf '%s\n' "$rpc_object" | grep -Eq '^glinet-reality-[0-9a-f]{16}$' || fail rpc-object
else
    rpc_object=glinet-reality
fi
[ -f "files/usr/lib/oui-httpd/rpc/$rpc_object" ] &&
    [ -f "files/usr/share/gl-validator.d/$rpc_object.lua" ] || fail rpc
lua -e 'assert(type(require("cjson.safe").decode) == "function")' || fail lua-json
manager=files/usr/libexec/glinet-reality/reality-subscriptions
[ -x "$manager" ] || fail manager-executable
runtime=${manager%/reality-subscriptions}
if [ -f "$runtime/preview-dns.json" ]; then
    for script in preflight.sh lease.sh lease-clock.sh lan-policy.sh; do
        sh -n "$runtime/$script" || fail runtime-script
    done
    if discovery=$(timeout 8 sh "$runtime/preflight.sh"); then
        [ -n "$discovery" ] || fail runtime-discovery
    else
        [ "$discovery" = stock-vpn-active ] || fail "${discovery:-runtime-discovery}"
    fi
fi
printf '%s\n' '{"action":"configure","new":true,"id":"fixture","intervalHours":6,"source":"https://subscriptions.example/subscription/fixture-only"}' |
    timeout 10 "$manager" oui --root "$scratch/state" > reply || fail manager
grep -q '"state":"configured"' reply || fail manager-configure
printf '%s\n' '{"action":"list"}' |
    timeout 10 "$manager" oui --root "$scratch/state" > reply || fail manager
grep -q '"id":"fixture"' reply || fail manager-list
if grep -q 'fixture-only' reply; then fail private-reply; fi
printf 'PASS arm64-manager-and-oui-assets\n'

if [ "$requested_mode" = install-preview ]; then install_preview "$requested_port"; fi
if [ "$requested_mode" = upgrade-preview ]; then
    [ -n "$requested_upgrade_from" ] || fail existing-plugin-version
    install_preview "$requested_port" "$requested_upgrade_from"
fi

cd /
cleanup
trap - EXIT
[ ! -e "$scratch" ] || fail cleanup
[ "$baseline" = "$(network_config)" ] || fail network-changed
printf 'PASS temporary-files-removed-and-network-matched\n'
printf 'REALITY_PACKAGE_PREFLIGHT_END\n'
