#!/bin/sh

# Read-only discovery for the packaged IPv4 trial.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

fail() {
    if [ "$explain" = yes ]; then printf '%s %s\n' "$1" "$check"
    else printf '%s\n' "$1"; fi
    exit 1
}
device_name() { case "$1" in ''|-*|*[!a-zA-Z0-9_.-]*) return 1 ;; esac; }

explain=no
[ "${1:-}" != --explain ] || explain=yes
check=firmware
[ "$(uname -m)" = aarch64 ] &&
    [ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] &&
    [ "$(cat /etc/glversion)" = 4.11.3 ] &&
    grep -qx "DISTRIB_REVISION='r15812+1103-46b6ee7ffc'" /etc/openwrt_release ||
    fail tunnel-network-unsupported
check=tools
for command in ip iptables iptables-save ipset ubus jsonfilter conntrack flock dnsmasq; do
    command -v "$command" >/dev/null || fail tunnel-network-unsupported
done
check=legacy-firewall
iptables -V | grep -q '(legacy)' || fail tunnel-network-unsupported
check=tproxy-module
[ -d /sys/module/xt_TPROXY ] || fail tunnel-network-unsupported
check=ipv6-forwarding
[ "$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6)" = 1 ] || fail tunnel-network-unsupported
check=ipv6-default-route
v6_routes=$(ip -6 route show table all) || fail tunnel-network-unsupported
if printf '%s\n' "$v6_routes" | grep -Eq '^(default|::/0)( |$)'; then fail tunnel-network-unsupported; fi
check=ipv4-offload
firewall=$(iptables-save) || fail tunnel-network-unsupported
if printf '%s\n' "$firewall" | grep -Eq ' -j FLOWOFFLOAD( |$)'; then fail tunnel-network-unsupported; fi

for tool in awg wg; do
    check=$tool
    command -v "$tool" >/dev/null || fail stock-vpn-unknown
    interfaces=$("$tool" show interfaces) || fail stock-vpn-unknown
    for device in $interfaces; do
        device_name "$device" || fail stock-vpn-unknown
        link=$(ip -o link show dev "$device") || fail stock-vpn-unknown
        flags=${link#*<}
        [ "$flags" != "$link" ] || fail stock-vpn-unknown
        case ",${flags%%>*}," in *,UP,*) fail stock-vpn-active ;; esac
    done
done
check=tun-interfaces
tunnels=$(ip tuntap show) || fail stock-vpn-unknown
if [ -n "$tunnels" ]; then fail stock-vpn-active; fi

check=lan-wan-status
lan=$(ubus -t 4 call network.interface.lan status) || fail tunnel-network-unsupported
wan=$(ubus -t 4 call network.interface.wan status) || fail tunnel-network-unsupported
bridge=$(jsonfilter -s "$lan" -e '@.l3_device') || fail tunnel-network-unsupported
uplink=$(jsonfilter -s "$wan" -e '@.l3_device') || fail tunnel-network-unsupported
gateway=$(jsonfilter -s "$lan" -e '@["ipv4-address"][0].address') || fail tunnel-network-unsupported
device_name "$bridge" && device_name "$uplink" && [ "$bridge" != "$uplink" ] &&
    [ -d "/sys/class/net/$bridge/bridge" ] || fail tunnel-network-unsupported
check=wan-default-route
ip -4 route show default table main dev "$uplink" | grep -q '^default ' || fail tunnel-network-unsupported
check=lan-prefix
links=$(ip -4 route show table main scope link) || fail tunnel-network-unsupported
subnet=$(printf '%s\n' "$links" | awk -v device="$bridge" '
    $1 ~ /^[0-9.]+\/[0-9]+$/ {for (i=2; i<NF; i++) if ($i=="dev" && $(i+1)==device) {count++; cidr=$1}}
    END {if (count==1) print cidr}
') || fail tunnel-network-unsupported
[ -n "$subnet" ] || fail tunnel-network-unsupported
check=extra-lan-bridges
for device in $(printf '%s\n' "$links" | awk '{for (i=2;i<NF;i++) if ($i=="dev") print $(i+1)}'); do
    case "$device" in "$bridge"|"$uplink") continue ;; esac
    device_name "$device" && [ ! -d "/sys/class/net/$device/bridge" ] || fail tunnel-network-unsupported
done
check=early-ipv4-policy
early=$(ip -4 rule show) || fail tunnel-network-unsupported
stock_table=$(printf '%s\n' "$early" | awk '
    $1+0>0 && $1+0<10 {
        if ($1!="1:" || $2!="from" || $3!="all" || $NF!="16800" || $(NF-1)!="lookup") exit 1
        seen=1
    }
    END { if (seen) print "16800" }
') || fail tunnel-network-unsupported
if [ -n "$stock_table" ]; then
    [ -z "$(ip -4 route show table "$stock_table" 2>/dev/null)" ] || fail tunnel-network-unsupported
fi
if [ "$explain" = yes ]; then printf 'compatible\n'
else printf '%s %s %s %s\n' "$bridge" "$subnet" "$gateway" "$uplink"; fi
