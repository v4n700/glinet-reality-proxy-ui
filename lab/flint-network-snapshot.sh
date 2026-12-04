# Shared by isolated Flint 2 trials. Only labels and digests leave the router.

runtime_fingerprint() {
    label=$1
    shift
    state=$("$@") || return 1
    digest=$(printf '%s\n' "$state" | awk -v label="$label" '
        label ~ /^iptables/ && /^#/ { next }
        label ~ /^iptables/ {
            sub(/^\[[0-9]+:[0-9]+\][[:space:]]+/, "")
            if (/^:/) sub(/[[:space:]]+\[[0-9]+:[0-9]+\]$/, "")
        }
        label ~ /-routes$/ { gsub(/[[:space:]]+expires[[:space:]]+[0-9]+sec/, "") }
        { print }
    ' | sha256sum | cut -d ' ' -f 1)
    [ "${#digest}" -eq 64 ] || return 1
    printf '%s %s\n' "$label" "$digest"
}

network_snapshot() {
    runtime_fingerprint ipv4-rules ip -4 rule show || return 1
    runtime_fingerprint ipv6-rules ip -6 rule show || return 1
    runtime_fingerprint ipv4-routes ip -4 route show table all || return 1
    runtime_fingerprint ipv6-routes ip -6 route show table all || return 1
    runtime_fingerprint iptables4 iptables-save || return 1
    runtime_fingerprint iptables6 ip6tables-save || return 1
    for config in network firewall dhcp route_policy; do
        [ -r "/etc/config/$config" ] || return 1
        digest=$(sha256sum "/etc/config/$config" | cut -d ' ' -f 1)
        [ "${#digest}" -eq 64 ] || return 1
        printf 'uci-%s %s\n' "$config" "$digest"
    done
}

print_network_comparison() {
    if [ "$1" = "$2" ]; then
        printf 'NETWORK baseline-matched\n'
    else
        printf 'NETWORK baseline-differed\n'
    fi
    printf '%s\n%s\n' "$1" "$2" | awk '
        $1 in first { print "NETWORK_ITEM", $1, first[$1] == $2 ? "matched" : "differed"; next }
        { first[$1] = $2 }
    '
}
