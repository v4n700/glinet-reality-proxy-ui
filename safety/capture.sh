#!/bin/sh
# Stdout is a confidential frame. The Windows launcher encrypts it in memory.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
exec 2>/dev/null

printf '%s\n' 'GLINET_REALITY_RECOVERY_V1'
for path in /tmp/sysinfo/model /etc/glversion /etc/openwrt_release; do
    printf '\n[%s]\n' "$path"
    cat "$path"
done
printf '\n[packages]\n'
opkg list-installed
for family in 4 6; do
    printf '\n[IPv%s rules and routes]\n' "$family"
    ip "-$family" rule show
    ip "-$family" route show table all
done
printf '\n[iptables]\n'
iptables-save
printf '\n[ip6tables]\n'
ip6tables-save
printf '\n[ipset]\n'
ipset save
printf '\n[nftables]\n'
if command -v nft >/dev/null; then nft -nn list ruleset || printf 'nft listing unavailable\n'; fi
printf '\n%s\n' 'GLINET_REALITY_ARCHIVE_START_V1'
exec /sbin/sysupgrade -b -
