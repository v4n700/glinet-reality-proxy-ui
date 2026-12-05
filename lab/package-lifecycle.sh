#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
exec 2>/dev/null

fail() { printf 'ERROR %s\n' "$1"; exit 1; }

network_config() {
    sha256sum /etc/config/network /etc/config/firewall /etc/config/dhcp /etc/config/route_policy /etc/opkg.conf /etc/opkg/customfeeds.conf
    ip -4 rule show
    ip -6 rule show
    ip -4 route show default
    ip -6 route show default
}

opkg_trial() {
    OPKG_CONF_DIR="$scratch/conf.d" OPKG_KEYS="$scratch/keys" timeout 35 opkg -f "$scratch/opkg.conf" "$@"
}

remove_test_packages() {
    for package in glinet-reality-plugin glinet-reality-xray; do
        state=$(opkg_trial status "$package") || return 1
        if printf '%s\n' "$state" | grep -Eq '^Status: .* (installed|unpacked|half-configured|half-installed)$'; then
            opkg_trial remove "$package" > "$scratch/cleanup.log" || return 1
        fi
    done
}

finish_test_packages() {
    tries=15
    until remove_test_packages; do
        tries=$((tries - 1))
        [ "$tries" -gt 0 ] || return 1
        sleep 1
    done
}

write_feed() {
    cat > "$scratch/opkg.conf" <<EOF
dest root /
lists_dir ext $scratch/lists
option check_signature
arch all 1
arch noarch 1
arch aarch64_cortex-a53 10
src/gz glinet_reality_lifecycle http://127.0.0.1:$port/$1
EOF
}

cleanup() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    cleanup_error=''
    if [ "$packages_owned" = yes ] && ! finish_test_packages; then
        cleanup_error=cleanup-packages
    fi
    if [ "$mode" = panel ] && ! restore_panel_feed; then cleanup_error=cleanup-source; fi
    if [ -n "$server" ]; then
        kill "$server" 2>/dev/null || :
        wait "$server" 2>/dev/null || :
    fi
    cd /
    case "$scratch" in
        /tmp/glinet-reality-lifecycle.*) rm -rf -- "$scratch" ;;
    esac
    if [ -e "$scratch" ]; then fail cleanup-files; fi
    if [ "$baseline" != "$(network_config)" ]; then fail network-changed; fi
    [ -z "$cleanup_error" ] || fail "$cleanup_error"
    printf 'PASS temporary-files-removed-and-network-matched\n'
    if [ "$status" -eq 0 ]; then printf 'REALITY_PACKAGE_PREFLIGHT_END\n'; fi
    exit "$status"
}

printf 'REALITY_PACKAGE_PREFLIGHT_V1\n'
port=$1
mode=${2:-cli}
case "$mode" in cli|panel) ;; *) fail mode ;; esac
case "$port" in ''|*[!0-9]*) fail port ;; esac
[ "$port" -ge 49152 ] && [ "$port" -le 60999 ] || fail port
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || fail model
[ "$(cat /etc/glversion)" = 4.11.3 ] || fail firmware
[ "$(uname -m)" = aarch64 ] || fail architecture
grep -Eq '^[[:space:]]*option[[:space:]]+check_signature([[:space:]]|$)' /etc/opkg.conf || fail signature-policy
for command in usign opkg opkg-key uhttpd curl cmp tar timeout ip; do
    command -v "$command" >/dev/null || fail "command-$command"
done
[ ! -e /etc/glinet-reality ] && [ ! -L /etc/glinet-reality ] || fail existing-state
baseline=$(network_config) || fail network-check

scratch=$(mktemp -d /tmp/glinet-reality-lifecycle.XXXXXX) || fail workspace
server=''
packages_owned=no
panel_linked=no
regional_file=''
cache_file=''
cache_sig=''
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mkdir "$scratch/repo" "$scratch/conf.d" "$scratch/keys" "$scratch/lists"
release=${4:-}
printf '%s\n' "$release" | grep -Eq '^0\.1\.0~preview[0-9]+$' || fail release
initial=$release-1
upgrade=$release-2
if [ "$mode" = panel ]; then
    case "${3:-}" in /tmp/glinet-reality-bootstrap.??????) ;; *) fail workspace ;; esac
    mv "$3/$initial" "$3/$upgrade" "$scratch/repo/" || fail upload
else
    tar -xf - -C "$scratch/repo" || fail upload
fi

for version in "$initial" "$upgrade"; do
    (
        cd "$scratch/repo/$version"
        set -- reality-*.pub
        [ "$#" -eq 1 ] && [ -f "$1" ] &&
            usign -q -V -m Packages -p "$1" -x Packages.sig &&
            sha256sum -c SHA256SUMS >/dev/null &&
            gzip -cd Packages.gz | cmp - Packages
    ) || fail signature
done
set -- "$scratch/repo/$initial"/reality-*.pub
feed_key=$1
OPKG_KEYS="$scratch/keys" opkg-key add "$1" >/dev/null || fail key
printf 'PASS both-indices-signed\n'

mkdir "$scratch/binary" "$scratch/manager-test"
set -- "$scratch/repo/$initial"/glinet-reality-plugin_*.ipk
tar -xzOf "$1" ./data.tar.gz |
    tar -xzf - -C "$scratch/binary" ./usr/libexec/glinet-reality/reality-subscriptions || fail binary-unpack
manager_fixture="$scratch/binary/usr/libexec/glinet-reality/reality-subscriptions"
[ -x "$manager_fixture" ] || fail binary-mode
printf '%s\n' '{"action":"list"}' |
    timeout 10 "$manager_fixture" oui --root "$scratch/manager-test" | grep -q '^{}$' || fail binary-start

write_feed "$initial"
if opkg_trial list-installed | grep -Eq '^glinet-reality-(plugin|xray) - '; then
    fail existing-package
fi
for dependency in ca-bundle gl-oui-rpc; do
    opkg_trial list-installed "$dependency" | grep -q "^$dependency - " || fail existing-dependency
done

uhttpd -f -p "127.0.0.1:$port" -h "$scratch/repo" -c /dev/null -D -S > "$scratch/http.log" 2>&1 &
server=$!
sleep 1
kill -0 "$server" || fail http-server
curl -fsS --noproxy '*' --max-time 3 "http://127.0.0.1:$port/$initial/Packages.sig" |
    cmp - "$scratch/repo/$initial/Packages.sig" || fail loopback-source

opkg_trial update > "$scratch/opkg.log" || fail opkg-index
opkg_trial list glinet-reality-plugin | grep -Fq "glinet-reality-plugin - $initial -" || fail opkg-list
printf 'PASS stock-opkg-finds-signed-package\n'

packages_owned=yes
if [ "$mode" = panel ]; then
    publish_panel_feed "$feed_key"
    printf 'STAGE install-in-panel\n'
    wait_panel panel-install-timeout at_version "$initial"
else
    opkg_trial install glinet-reality-plugin > "$scratch/opkg.log" || fail opkg-install
fi
opkg_trial list-installed glinet-reality-xray | grep -q '^glinet-reality-xray - ' || fail dependency
opkg_trial list-installed glinet-reality-plugin | grep -Fq "glinet-reality-plugin - $initial" || fail install-version
test -r /usr/share/oui/menu.d/glinet-reality.json || fail menu
test -r /www/views/gl-sdk4-ui-glinet-reality.common.js.gz || fail view
/etc/init.d/glinet-reality-subscriptions running || fail service
printf 'PASS installed-menu-and-scheduler\n'

manager=/usr/libexec/glinet-reality/reality-subscriptions
request() {
    printf '%s\n' "$1" | timeout 10 "$manager" oui --root /etc/glinet-reality
}
settings=/etc/glinet-reality/fixture/settings.json
if [ "$mode" = panel ]; then
    panel_socket_ready() {
        [ -S /var/run/glinet-reality/admin-panel.sock ] || [ -S /var/run/glinet-reality/panel.sock ]
    }
    wait_panel panel-socket-timeout panel_socket_ready
    printf 'STAGE open-reality-view\n'
    wait_panel panel-subscription-timeout test -f "$settings"
    printf 'PASS native-view-saved-fixture\n'
else
    request '{"action":"configure","new":true,"id":"fixture","intervalHours":6,"source":"https://subscriptions.example/subscription/fixture-only"}' |
        grep -q '"state":"configured"' || fail configure
fi
request '{"action":"set_enabled","id":"fixture","enabled":false}' |
    grep -q '"state":"disabled"' || fail pause
settings_before=$(sha256sum "$settings") || fail settings

write_feed "$upgrade"
opkg_trial update > "$scratch/opkg.log" || fail upgrade-index
if [ "$mode" = panel ]; then
    rm -- "$scratch/repo/current"
    ln -s "$upgrade" "$scratch/repo/current" || fail panel-repo-upgrade
    panel_index
    printf 'STAGE upgrade-in-panel\n'
    wait_panel panel-upgrade-timeout at_version "$upgrade"
else
    opkg_trial upgrade glinet-reality-plugin > "$scratch/opkg.log" || fail opkg-upgrade
fi
opkg_trial list-installed glinet-reality-plugin | grep -Fq "glinet-reality-plugin - $upgrade" || fail upgrade-version
[ "$settings_before" = "$(sha256sum "$settings")" ] || fail settings-changed
request '{"action":"list"}' | grep -q '"id":"fixture","state":"status","enabled":false' || fail upgrade-list
printf 'PASS upgrade-preserved-subscription\n'

if [ "$mode" = panel ]; then
    printf 'STAGE remove-in-panel\n'
    wait_panel panel-remove-timeout removed_from_panel
fi
finish_test_packages || fail opkg-remove
for path in /etc/glinet-reality /var/run/glinet-reality /etc/init.d/glinet-reality-subscriptions \
    /etc/rc.d/S95glinet-reality-subscriptions /etc/rc.d/K10glinet-reality-subscriptions \
    /usr/libexec/glinet-reality/reality-subscriptions /usr/libexec/glinet-reality/xray \
    /usr/share/oui/menu.d/glinet-reality.json /usr/lib/oui-httpd/rpc/glinet-reality /usr/lib/oui-httpd/rpc/glinet-reality-* \
    /usr/share/gl-validator.d/glinet-reality.lua /usr/share/gl-validator.d/glinet-reality-*.lua \
    /www/views/gl-sdk4-ui-glinet-reality.common.js.gz /www/views/glinet-reality.css; do
    [ ! -e "$path" ] && [ ! -L "$path" ] || fail removal-leftovers
done
packages_owned=no
printf 'PASS native-removal-clean\n'
