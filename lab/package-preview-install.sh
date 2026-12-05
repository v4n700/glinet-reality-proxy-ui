# Called after the signed feed and executable have passed package-preflight.sh.

preview_opkg() {
    OPKG_CONF_DIR="$scratch/conf.d" OPKG_KEYS="$scratch/keys" timeout 35 opkg -f "$scratch/opkg.conf" "$@"
}

preview_settings() {
    for file in /etc/glinet-reality/tunnel-plan.json /etc/glinet-reality/*/settings.json; do
        [ -f "$file" ] || continue
        sha256sum "$file" || return 1
    done
}

install_preview() {
    port=$1
    upgrade_from=${2:-}
    case "$port" in ''|*[!0-9]*) fail port ;; esac
    [ "$port" -ge 49152 ] && [ "$port" -le 60999 ] || fail port
    [ -s "$scratch/Packages.sig" ] || fail signature
    for command in uhttpd curl opkg-key; do
        command -v "$command" >/dev/null || fail "command-$command"
    done
    installed=$(opkg list-installed glinet-reality-plugin) || fail existing-plugin
    expected=$(awk '
        $0=="Package: glinet-reality-plugin" {plugin=1; next}
        plugin && /^Version: / {print $2; exit}
    ' "$scratch/Packages")
    [ -n "$expected" ] || fail install-version
    core_before=$(opkg list-installed glinet-reality-xray) || fail existing-core
    core_version=$(awk '
        $0=="Package: glinet-reality-xray" {core=1; next}
        core && /^Version: / {print $2; exit}
    ' Packages)
    if [ -n "$core_before" ] && [ "$core_before" != "glinet-reality-xray - $core_version" ]; then
        fail existing-core
    fi
    if [ -n "$upgrade_from" ]; then
        [ "$installed" = "glinet-reality-plugin - $upgrade_from" ] &&
            opkg compare-versions "$expected" '>' "$upgrade_from" || fail existing-plugin-version
        [ -n "$core_before" ] || fail existing-core
        [ ! -e /var/run/glinet-reality/active-lease ] || fail active-trial
        settings_before=$(preview_settings) || fail settings-check
    else
        [ -z "$installed" ] || fail existing-plugin
    fi
    stock_packages=$(opkg list-installed | awk '!/^glinet-reality-(plugin|xray) - /') || fail stock-package-check
    mkdir "$scratch/conf.d" "$scratch/keys" "$scratch/lists"
    OPKG_KEYS="$scratch/keys" opkg-key add "$scratch/$key" >/dev/null || fail key
    cat > "$scratch/opkg.conf" <<EOF
dest root /
lists_dir ext $scratch/lists
option check_signature
arch all 1
arch noarch 1
arch aarch64_cortex-a53 10
src/gz glinet_reality_preview http://127.0.0.1:$port
EOF
    uhttpd -f -p "127.0.0.1:$port" -h "$scratch" -c /dev/null -D -S > "$scratch/http.log" 2>&1 &
    server=$!
    tries=4
    until curl -fsS --noproxy '*' --max-time 2 "http://127.0.0.1:$port/Packages.sig" |
        cmp - "$scratch/Packages.sig"; do
        tries=$((tries - 1))
        [ "$tries" -gt 0 ] || fail loopback-source
        sleep 1
    done
    preview_opkg update > "$scratch/opkg.log" || fail opkg-signed-index
    printf 'PASS stock-opkg-finds-signed-package\n'
    if [ -n "$upgrade_from" ]; then
        preview_opkg upgrade glinet-reality-plugin > "$scratch/opkg.log" || fail opkg-preview-upgrade
        [ "$settings_before" = "$(preview_settings)" ] || fail settings-changed
        printf 'PASS preview-settings-preserved\n'
    elif ! preview_opkg install glinet-reality-plugin > "$scratch/opkg.log"; then
        preview_opkg remove glinet-reality-plugin >/dev/null || :
        if [ -z "$core_before" ]; then preview_opkg remove glinet-reality-xray >/dev/null || :; fi
        fail opkg-preview-install
    fi
    installed=$(opkg list-installed glinet-reality-plugin) || fail install-version
    [ "$installed" = "glinet-reality-plugin - $expected" ] || fail install-version
    [ "$stock_packages" = "$(opkg list-installed | awk '!/^glinet-reality-(plugin|xray) - /')" ] || fail stock-packages-changed
    tries=6
    while [ ! -S /var/run/glinet-reality/admin-panel.sock ] && [ ! -S /var/run/glinet-reality/panel.sock ]; do
        tries=$((tries - 1))
        [ "$tries" -gt 0 ] || fail panel-socket
        sleep 1
    done
    [ -z "$(ls -A /var/run/glinet-reality | grep -F -x active-lease || :)" ] || fail unexpected-auto-start
    printf 'PASS preview-installed-idle\n'
}
