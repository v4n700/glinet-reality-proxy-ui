#!/bin/sh

# These helpers run inside the guarded lifecycle session on the router.
publish_panel_feed() {
    panel_registry=/etc/opkg/customfeeds.conf
    panel_list=/var/opkg-lists/glinet_reality_lifecycle
    fingerprint=$(usign -F -p "$1") || fail panel-fingerprint
    case "$fingerprint" in ''|*[!0-9a-f]*) fail panel-fingerprint ;; esac
    [ "${#fingerprint}" -eq 16 ] || fail panel-fingerprint
    panel_key=/etc/opkg/keys/$fingerprint
    panel_line="src/gz glinet_reality_lifecycle http://127.0.0.1:$port/current"
    [ -f "$panel_registry" ] && [ ! -L "$panel_registry" ] || fail panel-registry
    [ -d /var/opkg-lists ] && [ -d /etc/opkg/keys ] || fail panel-directories
    [ ! -e "$panel_key" ] && [ ! -L "$panel_key" ] || fail panel-existing-key
    [ ! -e "$panel_list" ] && [ ! -L "$panel_list" ] || fail panel-existing-list
    [ ! -e "$panel_list.sig" ] && [ ! -L "$panel_list.sig" ] || fail panel-existing-signature
    if grep -Eq '^[[:space:]]*src/gz[[:space:]]+glinet_reality_lifecycle[[:space:]]' "$panel_registry"; then
        fail panel-existing-source
    fi
    cp -p "$panel_registry" "$scratch/original-feeds"
    cp -p "$panel_registry" "$scratch/panel-feeds"
    printf '\n%s\n' "$panel_line" >> "$scratch/panel-feeds"
    regional_file=$(mktemp /etc/opkg/.reality-feed.XXXXXX) || fail panel-registry-temp
    cp -p "$scratch/panel-feeds" "$regional_file" || fail panel-registry-copy
    cmp -s "$panel_registry" "$scratch/original-feeds" || fail panel-registry-changed
    panel_linked=yes
    mv -f "$regional_file" "$panel_registry" || fail panel-registry-set
    regional_file=''
    # A test key lives in RAM. The link cannot confer trust after a reboot.
    set -- "$scratch/keys/"*
    [ "$#" -eq 1 ] && [ -f "$1" ] && [ "${1##*/}" = "$fingerprint" ] || fail panel-key-source
    ln -s "$1" "$panel_key" || fail panel-key-link
    ln -s "$initial" "$scratch/repo/current" || fail panel-repo-link
    panel_index
}

panel_index() {
    cache_file=$(mktemp /var/opkg-lists/.reality-list.XXXXXX) || fail panel-cache-temp
    cache_sig=$(mktemp /var/opkg-lists/.reality-signature.XXXXXX) || fail panel-cache-temp
    cat "$scratch/lists/glinet_reality_lifecycle" > "$cache_file" || fail panel-cache-write
    cat "$scratch/lists/glinet_reality_lifecycle.sig" > "$cache_sig" || fail panel-signature-write
    OPKG_KEYS=/etc/opkg/keys opkg-key verify "$cache_sig" "$cache_file" || fail panel-signature
    chmod 0644 "$cache_file" "$cache_sig"
    mv -f "$cache_sig" "$panel_list.sig" || fail panel-signature-set
    cache_sig=''
    mv -f "$cache_file" "$panel_list" || fail panel-cache-set
    cache_file=''
    timeout 20 update_plugins_db offline > "$scratch/plug-ins.log" || fail panel-database
}

restore_panel_feed() {
    if [ -n "$regional_file" ]; then rm -f -- "$regional_file"; fi
    if [ -n "$cache_file" ]; then rm -f -- "$cache_file"; fi
    if [ -n "$cache_sig" ]; then rm -f -- "$cache_sig"; fi
    [ "$panel_linked" = yes ] || return 0
    rm -f -- "$panel_list" "$panel_list.sig"
    if [ -L "$panel_key" ] && [ "$(readlink "$panel_key")" = "$scratch/keys/${panel_key##*/}" ]; then
        rm -f -- "$panel_key"
    fi
    original=$(mktemp /etc/opkg/.reality-feed.XXXXXX) || return 1
    if cmp -s "$panel_registry" "$scratch/panel-feeds"; then
        cp -p "$scratch/original-feeds" "$original" || return 1
    else
        cp -p "$panel_registry" "$original" || return 1
        awk -v line="$panel_line" '$0 != line' "$panel_registry" > "$original" || return 1
    fi
    mv -f "$original" "$panel_registry" || return 1
    timeout 20 update_plugins_db offline > "$scratch/plug-ins.log"
}

installed_version() {
    awk -v package="$1" '
        BEGIN { RS = ""; FS = "\n" }
        $1 == "Package: " package {
            for (i = 1; i <= NF; i++) {
                if ($i ~ /^Version: /) version = substr($i, 10)
                if ($i ~ /^Status: .* installed$/) installed = 1
            }
            if (installed) print version
            exit
        }
    ' /usr/lib/opkg/status
}

wait_panel() {
    code=$1
    shift
    remaining=240
    until "$@"; do
        [ "$remaining" -gt 0 ] || fail "$code"
        sleep 2
        remaining=$((remaining - 2))
    done
}

at_version() {
    version=$(installed_version glinet-reality-plugin) || return 1
    [ "$version" = "$1" ]
}

removed_from_panel() {
    awk '
        BEGIN { RS = ""; FS = "\n" }
        $1 == "Package: glinet-reality-plugin" {
            for (i = 1; i <= NF; i++) {
                if ($i ~ /^Status: .* (installed|unpacked|half-configured|half-installed)$/)
                    active = 1
            }
        }
        END { exit active }
    ' /usr/lib/opkg/status
}
