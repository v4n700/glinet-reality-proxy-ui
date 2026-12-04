#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077

mode=$1
lease=$2
bridge=$3
lan=$4
gateway=$5
proxy_port=$6
classifier_port=$7
token=$8
lifetime=$9
dnsmasq=${10}

case "$lease" in /tmp/glinet-reality-policy.??????/lease) ;; *) exit 2 ;; esac
[ -d "$lease" ] && [ ! -L "$lease" ] || exit 2
case "$bridge" in ''|-*|*[!a-zA-Z0-9_.-]*) exit 2 ;; esac
case "$lan:$gateway" in *[!0-9./:]*) exit 2 ;; esac
case "$token" in *[!0-9a-f]*) exit 2 ;; esac
[ "${#token}" -eq 24 ] || exit 2
[ "$dnsmasq" = /usr/sbin/dnsmasq ] || exit 2
for port in "$proxy_port" "$classifier_port"; do
    case "$port" in ''|*[!0-9]*) exit 2 ;; esac
    [ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
done
case "$lifetime" in ''|*[!0-9]*) exit 2 ;; esac
[ "$lifetime" -ge 15 ] && [ "$lifetime" -le 180 ] || exit 2
scratch=${lease%/lease}
. "$scratch/lease-clock.sh"
set_name=glr_$token
tag=glinet-reality-split-$token
priority=10
table=1800
mark=0x80/0x80
media_client= media_wan=
media_reality=gmr_$token
media_direct=gmd_$token
if [ -f "$lease/media-peer" ]; then
    read -r media_client media_wan < "$lease/media-peer" || exit 2
    case "$media_client" in ''|*[!0-9.]*) exit 2 ;; esac
    case "$media_wan" in ''|-*|*[!a-zA-Z0-9_.-]*) exit 2 ;; esac
fi

rule() {
    local table chain action
    table=$1 chain=$2 action=$3
    shift 3
    if [ "$action" = add ]; then
        iptables -w 2 -t "$table" -I "$chain" 1 "$@" -m comment --comment "$tag"
    elif iptables -w 2 -t "$table" -C "$chain" "$@" -m comment --comment "$tag" 2>/dev/null; then
        iptables -w 2 -t "$table" -D "$chain" "$@" -m comment --comment "$tag"
    fi
}

guards() {
    local action protocol
    action=$1
    rule filter FORWARD "$action" -i "$bridge" -s "$lan" ! -d "$lan" \
        -m set --match-set "$set_name" dst -j DROP || return 1
    rule filter INPUT "$action" -i "$bridge" -s "$lan" -m mark --mark "$mark" \
        -m set --match-set "$set_name" dst -m addrtype ! --dst-type LOCAL -j ACCEPT || return 1
    for protocol in tcp udp; do
        rule filter INPUT "$action" -d "$gateway" -p "$protocol" --dport "$classifier_port" -j DROP || return 1
        rule filter INPUT "$action" -i "$bridge" -s "$lan" -d "$gateway" -p "$protocol" --dport "$classifier_port" \
            -m conntrack --ctstate DNAT --ctdir ORIGINAL --ctorigdst "$gateway" --ctorigdstport 53 -j ACCEPT || return 1
    done
}

redirects() {
    local action protocol
    action=$1
    for protocol in tcp udp; do
        rule mangle PREROUTING "$action" -i "$bridge" -s "$lan" ! -d "$lan" -m addrtype --dst-type UNICAST \
            -m set --match-set "$set_name" dst -p "$protocol" -j TPROXY \
            --on-ip 127.0.0.1 --on-port "$proxy_port" --tproxy-mark "$mark" || return 1
        rule nat PREROUTING "$action" -i "$bridge" -s "$lan" -d "$gateway" -p "$protocol" --dport 53 \
            -j REDIRECT --to-ports "$classifier_port" || return 1
    done
}

media_count_path() {
    local action chain name protocol
    action=$1 chain=$2 name=$3
    shift 3
    for protocol in tcp udp; do
        rule filter "$chain" "$action" "$@" -o "$bridge" -d "$media_client" -p "$protocol" --sport 443 \
            -m set --match-set "$name" src || return 1
        rule filter "$chain" "$action" "$@" -o "$bridge" -d "$media_client" -p "$protocol" --sport 443 \
            -m set ! --match-set "$name" src ! --update-counters -j SET --add-set "$name" src || return 1
    done
}

media_rules() {
    [ -n "$media_client" ] || return 0
    media_count_path "$1" OUTPUT "$media_reality" -m addrtype ! --src-type LOCAL &&
        media_count_path "$1" FORWARD "$media_direct" -i "$media_wan"
}

media_snapshot() {
    local path name data
    for path in reality direct; do
        if [ "$path" = reality ]; then name=$media_reality; else name=$media_direct; fi
        data=$(ipset save "$name") || return 1
        printf '%s\n' "$data" | awk -v path="$path" '
            $1 == "add" && $3 ~ /^[0-9.]+(\/32)?$/ && $4 == "packets" && $5 ~ /^[0-9]+$/ &&
                $6 == "bytes" && $7 ~ /^[0-9]+$/ { sub(/\/32$/, "", $3); print "MEDIA", path, $3, $5, $7 }
        ' || return 1
    done
    printf 'MEDIA complete\n'
}

media_finish() {
    local name
    [ -n "$media_client" ] || return 0
    media_rules remove || return 1
    if [ -f "$lease/media-active" ] && [ ! -f "$lease/media-snapshot" ]; then
        if media_snapshot > "$lease/media-next"; then mv -f "$lease/media-next" "$lease/media-snapshot" || :; fi
    fi
    for name in "$media_reality" "$media_direct"; do
        if ipset list -n | grep -Fxq "$name"; then ipset destroy "$name" || return 1; fi
    done
}

clear_dns_sessions() {
    local protocol remaining reply_port
    reply_port=$1
    for protocol in tcp udp; do
        set -- -f ipv4 -p "$protocol" --orig-src "$lan" --orig-dst "$gateway" --dport 53 --reply-port-src "$reply_port"
        conntrack -D "$@" >/dev/null 2>&1 || :
        remaining=$(conntrack -L "$@" 2>/dev/null) || return 1
        [ -z "$remaining" ] || return 1
    done
}

prepare() {
    [ "$(state)" = armed ] && [ "$(now)" -lt "$(cat "$lease/deadline")" ] || return 1
    [ -z "$(ip -4 rule show pref "$priority")" ] &&
        [ -z "$(ip -4 route show table "$table" 2>/dev/null)" ] || return 1
    ! ipset list -n | grep -Fxq "$set_name" || return 1
    if [ -n "$media_client" ]; then
        ! ipset list -n | grep -Fxq -e "$media_reality" -e "$media_direct" || return 1
    fi
    set_state preparing &&
        ipset create "$set_name" hash:net family inet maxelem 65536 &&
        guards add || return 1
    if [ -n "$media_client" ]; then
        ipset create "$media_reality" hash:net family inet maxelem 4096 counters &&
            ipset create "$media_direct" hash:net family inet maxelem 4096 counters || return 1
    fi
    set_state prepared
}

apply() {
    [ "$(state)" = prepared ] && [ "$(now)" -lt "$(cat "$lease/deadline")" ] || return 1
    set_state applying &&
        ip -4 route add local 0.0.0.0/0 dev lo table "$table" &&
        ip -4 rule add pref "$priority" iif "$bridge" from "$lan" fwmark "$mark" lookup "$table" &&
        redirects add && clear_dns_sessions 53 && media_rules add || return 1
    if [ -n "$media_client" ]; then : > "$lease/media-active" || return 1; fi
    set_state active
}

stop_processes() {
    local service exe pid running
    running=no
    for service in xray doh classifier; do
        [ -f "$lease/$service.pid" ] || continue
        read -r pid < "$lease/$service.pid" || return 1
        case "$pid" in ''|*[!0-9]*) return 1 ;; esac
        case "$service" in
            xray) exe="$scratch/xray" ;;
            doh) exe="$scratch/helper" ;;
            classifier) exe="$dnsmasq" ;;
        esac
        if [ "$(readlink "/proc/$pid/exe" 2>/dev/null || :)" = "$exe" ]; then
            kill -TERM "$pid" || return 1
            running=yes
        fi
    done
    [ "$running" = no ]
}

revert() {
    case "$(state)" in armed) set_state reverted; return ;; esac
    media_finish || return 1
    if ipset list -n | grep -Fxq "$set_name"; then
        redirects remove && clear_dns_sessions "$classifier_port" && stop_processes && guards remove || return 1
        ipset destroy "$set_name" || return 1
    fi
    ip -4 rule del pref "$priority" iif "$bridge" from "$lan" fwmark "$mark" lookup "$table" 2>/dev/null || :
    ip -4 route del local 0.0.0.0/0 dev lo table "$table" 2>/dev/null || :
    [ -z "$(ip -4 rule show pref "$priority")" ] && [ -z "$(ip -4 route show table "$table" 2>/dev/null)" ] || return 1
    saved=$(iptables-save) || return 1
    case "$saved" in *"$tag"*) return 1 ;; esac
    set_state reverted
}

case "$mode" in
    watch)
        watch || exit 1
        if [ -f "$lease/controller.pid" ]; then
            read -r controller < "$lease/controller.pid" || exit 1
            case "$controller" in ''|*[!0-9]*) exit 1 ;; esac
            if [ ! -e "/proc/$controller" ]; then rm -rf -- "$scratch"; fi
        fi ;;
    prepare) locked prepare ;;
    apply) locked apply ;;
    revert) locked revert ;;
    *) exit 2 ;;
esac
