#!/bin/sh

# Temporary TCP port mapping and independent rollback. Paths and ports are
# supplied by the isolated fixture. The command only owns its tagged rules.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077

mode=$1
lease=$2
ingress=$3
source_ip=$4
destination=$5
destination_port=$6
listener=$7
listener_port=$8
tag=$9
lifetime=${10}

case "$lease" in /tmp/glinet-reality-policy.??????/lease) ;; *) exit 2 ;; esac
[ -d "$lease" ] && [ ! -L "$lease" ] || exit 2
case "$ingress" in ''|*[!a-zA-Z0-9_.-]*) exit 2 ;; esac
case "$tag" in ''|*[!0-9a-f]*) exit 2 ;; esac
[ "${#tag}" -eq 24 ] || exit 2
tag=glinet-reality-lease-$tag

for address in "$source_ip" "$destination" "$listener"; do
    printf '%s\n' "$address" | awk -F. '
        NF != 4 { exit 1 }
        { for (i = 1; i <= 4; i++) if ($i !~ /^[0-9]+$/ || $i + 0 > 255) exit 1 }
    ' || exit 2
done
for port in "$destination_port" "$listener_port"; do
    case "$port" in ''|*[!0-9]*) exit 2 ;; esac
    [ "$port" -ge 1024 ] && [ "$port" -le 65535 ] || exit 2
done
case "$lifetime" in ''|*[!0-9]*) exit 2 ;; esac
[ "$lifetime" -ge 5 ] && [ "$lifetime" -le 180 ] || exit 2
. "${lease%/lease}/lease-clock.sh"

rule() {
    table=$1 chain=$2 action=$3
    shift 3
    if [ "$action" = add ]; then
        iptables -w 2 -t "$table" -I "$chain" 1 "$@" -m comment --comment "$tag"
    elif iptables -w 2 -t "$table" -C "$chain" "$@" -m comment --comment "$tag" 2>/dev/null; then
        iptables -w 2 -t "$table" -D "$chain" "$@" -m comment --comment "$tag"
    fi
}

forward_guard() {
    rule filter FORWARD "$1" -i "$ingress" -s "$source_ip" -d "$destination" \
        -p tcp --dport "$destination_port" -j DROP
}

listener_guard() {
    rule filter INPUT "$1" -d "$listener" -p tcp --dport "$listener_port" -j DROP
}

listener_accept() {
    rule filter INPUT "$1" -i "$ingress" -s "$source_ip" -d "$listener" \
        -p tcp --dport "$listener_port" -m conntrack --ctstate DNAT --ctdir ORIGINAL \
        --ctorigdst "$destination" --ctorigdstport "$destination_port" -j ACCEPT
}

redirect() {
    rule nat PREROUTING "$1" -i "$ingress" -s "$source_ip" -d "$destination" \
        -p tcp --dport "$destination_port" -j REDIRECT --to-ports "$listener_port"
}

conntrack_flow() {
    conntrack "$1" -f ipv4 -p tcp --orig-src "$source_ip" --orig-dst "$destination" \
        --dport "$destination_port"
}

clear_connections() {
    [ -f "$lease/redirect-pending" ] || return 0
    conntrack_flow -D >/dev/null 2>&1 || :
    remaining=$(conntrack_flow -L 2>/dev/null) || return 1
    [ -z "$remaining" ]
}

revert() {
    redirect remove || return 1
    listener_accept remove || return 1
    clear_connections || return 1
    listener_guard remove || return 1
    forward_guard remove || return 1
    saved=$(iptables-save) || return 1
    case "$saved" in *"$tag"*) return 1 ;; esac
    set_state reverted
}

apply() {
    [ "$(state)" = armed ] && [ "$(now)" -lt "$(cat "$lease/deadline")" ] || return 1
    set_state applying || return 1
    forward_guard add && listener_guard add && listener_accept add &&
        : > "$lease/redirect-pending" && redirect add && set_state active
}

case "$mode" in
    watch) watch ;;
    apply) locked apply ;;
    revert) locked revert ;;
    *) exit 2 ;;
esac
