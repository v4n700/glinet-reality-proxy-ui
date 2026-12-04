#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077

mode=$1
lease=$2
bridge=$3
source_ip=$4
source_mac=$5
lan=$6
proxy_port=$7
dns_port=$8
tag=$9
lifetime=${10}

case "$lease" in /tmp/glinet-reality-policy.??????/lease) ;; *) exit 2 ;; esac
[ -d "$lease" ] && [ ! -L "$lease" ] || exit 2
case "$bridge" in ''|*[!a-zA-Z0-9_.-]*) exit 2 ;; esac
case "$source_ip:$lan" in ''|*[!0-9./:]*) exit 2 ;; esac
printf '%s\n' "$source_mac" | grep -Eq '^([0-9a-f]{2}:){5}[0-9a-f]{2}$' || exit 2
case "$tag" in ''|*[!0-9a-f]*) exit 2 ;; esac
[ "${#tag}" -eq 24 ] || exit 2
tag=glinet-reality-tv-$tag
for port in "$proxy_port" "$dns_port"; do
    case "$port" in ''|*[!0-9]*) exit 2 ;; esac
    [ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
done
case "$lifetime" in ''|*[!0-9]*) exit 2 ;; esac
[ "$lifetime" -ge 15 ] && [ "$lifetime" -le 180 ] || exit 2
. "${lease%/lease}/lease-clock.sh"

proxy_rule=10
guard_rule=11
proxy_table=1800
guard_table=1801
mark=0x80/0x80

rule() {
    local family table chain action firewall_command
    family=$1 table=$2 chain=$3 action=$4
    shift 4
    firewall_command=iptables
    if [ "$family" -eq 6 ]; then firewall_command=ip6tables; fi
    if [ "$action" = add ]; then
        "$firewall_command" -w 2 -t "$table" -I "$chain" 1 "$@" -m comment --comment "$tag"
    elif "$firewall_command" -w 2 -t "$table" -C "$chain" "$@" -m comment --comment "$tag" 2>/dev/null; then
        "$firewall_command" -w 2 -t "$table" -D "$chain" "$@" -m comment --comment "$tag"
    fi
}

tv_rule() {
    local family table chain action
    family=$1 table=$2 chain=$3 action=$4
    shift 4
    if [ "$family" -eq 4 ]; then set -- -s "$source_ip" "$@"; fi
    rule "$family" "$table" "$chain" "$action" -i "$bridge" -m mac --mac-source "$source_mac" "$@"
}

filters() {
    local action protocol
    action=$1
    for protocol in tcp udp; do
        rule 4 filter INPUT "$action" -m addrtype --dst-type LOCAL -p "$protocol" --dport "$dns_port" -j DROP || return 1
        tv_rule 4 filter INPUT "$action" -p "$protocol" --dport "$dns_port" -m conntrack \
            --ctstate DNAT --ctdir ORIGINAL --ctorigdstport 53 -j ACCEPT || return 1
        tv_rule 4 filter INPUT "$action" -p "$protocol" --dport 53 -j DROP || return 1
        tv_rule 6 filter INPUT "$action" -p "$protocol" --dport 53 -j DROP || return 1
    done
    tv_rule 4 filter INPUT "$action" -m mark --mark "$mark" -m addrtype ! --dst-type LOCAL -j ACCEPT || return 1
    if [ -f "$lease/tcp-only" ]; then
        tv_rule 4 filter INPUT "$action" -m mark --mark "$mark" -p udp --dport 443 \
            -j REJECT --reject-with icmp-port-unreachable || return 1
    fi
    tv_rule 6 filter FORWARD "$action" -j DROP
}

redirects() {
    local action protocol
    action=$1
    for protocol in tcp udp; do
        tv_rule 4 mangle PREROUTING "$action" ! -d "$lan" -m addrtype --dst-type UNICAST \
            -p "$protocol" ! --dport 53 -j TPROXY --on-ip 127.0.0.1 --on-port "$proxy_port" --tproxy-mark "$mark" || return 1
        tv_rule 4 nat PREROUTING "$action" -p "$protocol" --dport 53 -j REDIRECT --to-ports "$dns_port" || return 1
    done
}

clear_dns_sessions() {
    local protocol remaining
    for protocol in tcp udp; do
        conntrack -D -f ipv4 -p "$protocol" --orig-src "$source_ip" --dport 53 >/dev/null 2>&1 || :
        remaining=$(conntrack -L -f ipv4 -p "$protocol" --orig-src "$source_ip" --dport 53 2>/dev/null) || return 1
        [ -z "$remaining" ] || return 1
    done
}

route_add() {
    ip -4 route add unreachable default table "$guard_table" &&
        ip -4 route add throw "$lan" table "$guard_table" &&
        ip -4 rule add pref "$guard_rule" iif "$bridge" from "$source_ip" lookup "$guard_table" &&
        ip -4 route add local 0.0.0.0/0 dev lo table "$proxy_table" &&
        ip -4 rule add pref "$proxy_rule" iif "$bridge" from "$source_ip" fwmark "$mark" lookup "$proxy_table"
}

route_remove() {
    ip -4 rule del pref "$proxy_rule" iif "$bridge" from "$source_ip" fwmark "$mark" lookup "$proxy_table" 2>/dev/null || :
    ip -4 route del local 0.0.0.0/0 dev lo table "$proxy_table" 2>/dev/null || :
    ip -4 rule del pref "$guard_rule" iif "$bridge" from "$source_ip" lookup "$guard_table" 2>/dev/null || :
    ip -4 route del unreachable default table "$guard_table" 2>/dev/null || :
    ip -4 route del throw "$lan" table "$guard_table" 2>/dev/null || :
    [ -z "$(ip -4 rule show pref "$proxy_rule")" ] && [ -z "$(ip -4 rule show pref "$guard_rule")" ] &&
        [ -z "$(ip -4 route show table "$proxy_table" 2>/dev/null)" ] &&
        [ -z "$(ip -4 route show table "$guard_table" 2>/dev/null)" ]
}

prepare() {
    [ "$(state)" = armed ] && [ "$(now)" -lt "$(cat "$lease/deadline")" ] || return 1
    [ -z "$(ip -4 rule show pref "$proxy_rule")" ] && [ -z "$(ip -4 rule show pref "$guard_rule")" ] &&
        [ -z "$(ip -4 route show table "$proxy_table" 2>/dev/null)" ] &&
        [ -z "$(ip -4 route show table "$guard_table" 2>/dev/null)" ] || return 1
    set_state preparing && filters add && set_state prepared
}

apply() {
    [ "$(state)" = prepared ] && [ "$(now)" -lt "$(cat "$lease/deadline")" ] || return 1
    set_state applying && : > "$lease/routing-pending" && route_add && redirects add &&
        clear_dns_sessions && set_state active
}

revert() {
    if [ "$(state)" = armed ]; then
        set_state reverted
        return
    fi
    if [ -f "$lease/routing-pending" ]; then
        redirects remove && clear_dns_sessions && route_remove || return 1
    fi
    running=no
    for service in xray doh; do
        [ -f "$lease/$service.pid" ] || continue
        pid=$(cat "$lease/$service.pid") || return 1
        case "$pid" in ''|*[!0-9]*) return 1 ;; esac
        executable=$service
        if [ "$service" = doh ]; then executable=helper; fi
        if [ "$(readlink "/proc/$pid/exe" 2>/dev/null || :)" = "${lease%/lease}/$executable" ]; then
            kill -TERM "$pid" || return 1
            running=yes
        fi
    done
    [ "$running" = no ] || return 1
    filters remove || return 1
    saved=$(iptables-save && ip6tables-save) || return 1
    case "$saved" in *"$tag"*) return 1 ;; esac
    set_state reverted
}

watch_tv() {
    watch || return 1
    if [ -f "$lease/controller.pid" ]; then
        read -r controller_pid < "$lease/controller.pid"
        case "$controller_pid" in ''|*[!0-9]*) return 1 ;; esac
        if [ ! -e "/proc/$controller_pid" ]; then
            rm -rf -- "${lease%/lease}"
        fi
    fi
}

case "$mode" in
    watch) watch_tv ;;
    prepare) locked prepare ;;
    apply) locked apply ;;
    revert) locked revert ;;
    *) exit 2 ;;
esac
