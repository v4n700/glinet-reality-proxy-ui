# Invoked by TestKillSwitchLinuxPackets inside private mount and network namespaces.
set -eu
[ "${REALITY_TEST_PACKET_TRACE:-}" != 1 ] || set -x
work=$1
mount -t tmpfs -o mode=0755 tmpfs /run

for ns in client gateway wan; do
    ip netns add "$ns"
    ip -n "$ns" link set lo up
done
ip link add cli netns client type veth peer name lan netns gateway
ip link add uplink netns gateway type veth peer name outside netns wan
ip -n gateway link add br-lan type bridge
ip -n gateway link set lan master br-lan
ip -n gateway link set br-lan up
ip -n gateway link set lan up
ip -n gateway link set uplink up
ip -n client link set cli address 02:00:00:00:00:01 up
ip -n wan link set outside up

ip -n client address add 192.0.2.2/24 dev cli
ip -n gateway address add 192.0.2.1/24 dev br-lan
ip -n gateway address add 203.0.113.1/24 dev uplink
ip -n wan address add 203.0.113.2/24 dev outside
ip -n client route add default via 192.0.2.1
ip -n gateway route add default via 203.0.113.2
ip -n wan route add default via 203.0.113.1
ip netns exec gateway sysctl -qw net.ipv4.ip_forward=1

ip -n client -6 address add 2001:db8:0:1::2/64 dev cli nodad
ip -n gateway -6 address add 2001:db8:0:1::1/64 dev br-lan nodad
ip -n gateway -6 address add 2001:db8:0:2::1/64 dev uplink nodad
ip -n wan -6 address add 2001:db8:0:2::2/64 dev outside nodad
ip -n client -6 route add default via 2001:db8:0:1::1
ip -n gateway -6 route add default via 2001:db8:0:2::2
ip -n wan -6 route add default via 2001:db8:0:2::1
ip netns exec gateway sysctl -qw net.ipv6.conf.all.forwarding=1

# These public addresses model route decisions in the isolated gateway only.
# The endpoint check queries routing state without opening any remote socket.
ip -n gateway address add 9.9.9.9/32 dev br-lan
REALITY_TEST_PACKET_ENDPOINT=1 ip netns exec gateway "$REALITY_TEST_PACKET_BINARY" \
    -test.run '^TestPacketXrayEndpointRoute$'
ip -n gateway address del 9.9.9.9/32 dev br-lan
printf 'PASS endpoint checks reject local routes and verify the WAN for IPv4/IPv6\n'

alias_ip=198.18.6.1
protected4=198.51.100.10
ordinary4=198.51.100.11
protected6=2001:db8:1::7
ordinary6=2001:db8:3::7
for address in "$alias_ip" "$protected4" "$ordinary4"; do
    ip -n wan address add "$address/32" dev lo
done
for address in "$protected6" "$ordinary6"; do
    ip -n wan -6 address add "$address/128" dev outside nodad
done

ping_target() {
    case "$1" in
        *:*) ip netns exec client ping -6 -c 1 -W 2 "$1" ;;
        *) ip netns exec client ping -4 -c 1 -W 2 "$1" ;;
    esac
}
reachable() {
    if ! ping_target "$1" >/dev/null && ! ping_target "$1" >&2; then
        printf 'expected direct access to %s\n' "$1" >&2
        ip -n client -6 neigh show >&2
        ip -n gateway -6 neigh show >&2
        ip -n wan -6 neigh show >&2
        return 1
    fi
}
blocked() {
    if ping_target "$1" >/dev/null; then
        printf 'unexpected direct path to %s\n' "$1" >&2
        exit 1
    fi
}
check_guard() {
    reachable 192.0.2.1
    reachable "$ordinary4"
    reachable "$ordinary6"
    blocked "$alias_ip"
    blocked "$protected4"
    blocked "$protected6"
}

for address in "$alias_ip" "$protected4" "$ordinary4" "$protected6" "$ordinary6"; do
    reachable "$address"
done
printf 'PASS baseline direct IPv4/IPv6 paths\n'
ip netns exec gateway nft -f "$work/guard.nft"
check_guard
printf 'PASS cached alias and listed IPv4/IPv6 blocked, other traffic forwarded\n'

REALITY_TEST_PACKET_FIREWALL_REPAIR="$work" ip netns exec gateway "$REALITY_TEST_PACKET_BINARY" \
    -test.run '^TestPacketGuardFirewallRepair$'
check_guard
printf 'PASS changed nftables rules repaired without touching another table\n'

# Removing an xtables rule must not remove the independently owned nft guard.
ip netns exec gateway iptables-legacy -w -t filter -I FORWARD -m comment --comment fixture-stock -j ACCEPT
ip netns exec gateway iptables-legacy -w -t filter -D FORWARD -m comment --comment fixture-stock -j ACCEPT
check_guard
printf 'PASS legacy firewall change leaves protection intact\n'

ip netns exec gateway nft -f "$work/release.nft"
reachable "$alias_ip"
ip netns exec gateway nft -f "$work/restore.nft"
check_guard
printf 'PASS protection restored from saved policy\n'

ip -n client link set cli address 02:00:00:00:00:02
ip -n gateway -4 neigh flush dev br-lan
ip -n gateway -6 neigh flush dev br-lan
reachable "$alias_ip"
reachable "$protected6"
printf 'PASS unselected source keeps its direct path\n'

ip -n client link set cli address 02:00:00:00:00:01
ip -n gateway -4 neigh flush dev br-lan
ip -n gateway -6 neigh flush dev br-lan
ip netns exec gateway nft -f "$work/release.nft"
reachable "$alias_ip"
reachable "$protected6"
printf 'PASS explicit release restores direct forwarding\n'

if [ -n "${REALITY_TEST_PACKET_XRAY:-}" ]; then
    . "$work/domain-packets.sh"
fi
