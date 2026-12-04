#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
ulimit -c 0

fail() { printf 'ERROR %s\n' "$1"; exit 1; }
printf 'FLINT_POLICY_TRIAL_V1\n'
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || fail model
[ "$(cat /etc/glversion)" = 4.11.3 ] || fail firmware
[ "$(uname -m)" = aarch64 ] || fail architecture
for command in ip ipset iptables ip6tables iptables-save ip6tables-save conntrack flock sysctl curl timeout tar sha256sum; do
    command -v "$command" >/dev/null || fail "command-$command"
done
iptables -V | grep -q '(legacy)' && ip6tables -V | grep -q '(legacy)' || fail legacy-firewall
for module in veth xt_TPROXY xt_set ip_set_hash_net; do
    [ -d "/sys/module/$module" ] || fail "kernel-module-$module"
done
[ "$(readlink -f /usr/sbin/dnsmasq)" = /usr/sbin/dnsmasq ] || fail dnsmasq-binary
min_space=64000
[ "${4:-}" != --panel-runtime ] || min_space=76000
[ "$(df -k /tmp | awk 'END {print $4}')" -ge "$min_space" ] || fail tmp-space
if [ "$#" -eq 4 ]; then client_preflight "$4"; fi

host_snapshot() {
    network_snapshot || return 1
    runtime_fingerprint root-links ip -o link show || return 1
    runtime_fingerprint root-namespaces ip netns list
}

baseline=$(host_snapshot) || fail network-snapshot
scratch=$(mktemp -d /tmp/glinet-reality-policy.XXXXXX) || fail workspace

cleanup() {
    status=$?
    trap - EXIT
    trap '' HUP INT TERM
    case "$scratch" in
        /tmp/glinet-reality-policy.??????) rm -rf -- "$scratch" || fail cleanup ;;
        *) fail cleanup ;;
    esac
    [ ! -e "$scratch" ] || fail cleanup
    printf 'PASS temporary-files-removed\n'
    after=$(host_snapshot) || fail network-snapshot
    print_network_comparison "$baseline" "$after"
    [ "$baseline" = "$after" ] || fail network-changed
    printf 'FLINT_POLICY_TRIAL_END\n'
    exit "$status"
}

trap cleanup EXIT
trap 'exit 1' HUP INT TERM
mode=
if [ "${4:-}" = --panel-runtime ]; then
    mode=panel-runtime
    mkdir -p "$scratch/state/fixture"
fi
timeout -k 2 35 tar -xf - -C "$scratch" || fail transfer
[ "$(sha256sum "$scratch/xray" | awk '{print $1}')" = "$1" ] || fail xray-hash
[ "$(sha256sum "$scratch/helper" | awk '{print $1}')" = "$2" ] || fail helper-hash
chmod 0700 "$scratch/xray" "$scratch/helper"
if [ "$mode" = panel-runtime ]; then
    [ "$(sha256sum "$scratch/manager" | awk '{print $1}')" = "$5" ] || fail manager-hash
    chmod 0700 "$scratch/manager"
fi

if stock_destination_list | "$scratch/helper" compile-split-list - > "$scratch/stock.normalized" 2>/dev/null; then
    awk '
        { count[$1]++ }
        END { printf "STOCK_LIST %d %d %d\n", count["domain"], count["ipv4"], count["ipv6"] }
    ' "$scratch/stock.normalized"
fi
rm -f -- "$scratch/stock.normalized"

if ! (cd "$scratch" && ./helper supervise ./netns.sh "$scratch" "$3" "$mode" 2> "$scratch/supervisor.log"); then
    for file in supervisor origin management resolver xray-server xray-client panel-manager panel-xray panel-classifier; do
        if [ -s "$scratch/$file.log" ]; then
            head -n 8 "$scratch/$file.log" | sed "s/^/DIAG $file /"
        fi
    done
    if [ -s "$scratch/lease/watchdog.log" ]; then
        head -n 8 "$scratch/lease/watchdog.log" | sed 's/^/DIAG watchdog /'
    fi
    fail private-trial
fi
