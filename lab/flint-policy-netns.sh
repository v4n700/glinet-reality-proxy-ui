#!/bin/sh

set -eu
scratch=$1
token=$2
mode=${3:-}
client=realtest-client
gateway=realtest-gateway
origin=realtest-origin
client4=192.0.2.2
other4=192.0.2.3
management=192.0.2.1
management6=2001:db8:61:1::1
protected4=198.51.100.2
direct4=198.51.100.3
client6=2001:db8:61:1::2
other6=2001:db8:61:1::3
protected6=2001:db8:61:2::2
direct6=2001:db8:61:2::3
mark=0x80/0x80
table=180
selected4=realtest_selected4
selected6=realtest_selected6
resolver=/usr/sbin/dnsmasq
lease_installer=
lease_kind=tcp
dns_direct='192.0.2.11 2001:db8:61:3::11'
dns_proxy='192.0.2.12 2001:db8:61:3::12'

fail() { printf 'ERROR %s\n' "$1"; exit 1; }
pass() { printf 'PASS %s\n' "$1"; }

start() {
    namespace=$1 label=$2
    shift 2
    ip netns exec "$namespace" timeout -k 2 125 sh -c '
        printf "%s\n" "$$" > "$1"
        shift
        exec "$@"
    ' sh "$scratch/$label.pid" "$@" > "$scratch/$label.log" 2>&1 &
    printf '%s\n' "$!" > "$scratch/$label.job"
}

stop() {
    stop_namespace=$1 stop_label=$2 stop_command=$3 stop_signal=$4
    [ -r "$scratch/$stop_label.job" ] || return 0
    if [ -r "$scratch/$stop_label.pid" ]; then
        stop_pid=$(cat "$scratch/$stop_label.pid")
        case "$stop_pid" in
            ''|*[!0-9]*) return 1 ;;
        esac
        if [ -e "/proc/$stop_pid/ns/net" ]; then
            stop_pid_ns=$(readlink "/proc/$stop_pid/ns/net") || return 1
            stop_expected_ns=$(ip netns exec "$stop_namespace" readlink /proc/self/ns/net) || return 1
            [ "$stop_pid_ns" = "$stop_expected_ns" ] || return 1
            [ "$(readlink "/proc/$stop_pid/exe")" = "$stop_command" ] || return 1
            kill "-$stop_signal" "$stop_pid" || return 1
        fi
    fi
    wait "$(cat "$scratch/$stop_label.job")" 2>/dev/null || :
    rm -f "$scratch/$stop_label.pid" "$scratch/$stop_label.job"
}

cleanup() {
    run_status=$?
    cleanup_status=0
    trap - EXIT
    trap '' HUP INT TERM
    if [ -n "$lease_installer" ]; then
        kill "$lease_installer" 2>/dev/null || :
        wait "$lease_installer" 2>/dev/null || :
    fi
    if [ -f "$scratch/lease/state" ] && [ "$(cat "$scratch/lease/state")" != reverted ]; then
        tries=4
        until lease_control revert; do
            tries=$((tries - 1))
            if [ "$tries" -eq 0 ]; then cleanup_status=1; break; fi
            sleep 1
        done
        sleep 1
    fi
    stop "$gateway" xray-client "$scratch/xray" TERM || cleanup_status=1
    stop "$gateway" panel-manager "$scratch/manager" TERM || cleanup_status=1
    stop "$gateway" panel-classifier "$resolver" TERM || cleanup_status=1
    stop "$gateway" panel-xray "$scratch/xray" TERM || cleanup_status=1
    stop "$gateway" management "$scratch/helper" TERM || cleanup_status=1
    stop "$gateway" classifier "$resolver" TERM || cleanup_status=1
    stop "$gateway" resolver "$resolver" TERM || cleanup_status=1
    stop "$origin" xray-server "$scratch/xray" TERM || cleanup_status=1
    stop "$origin" origin "$scratch/helper" TERM || cleanup_status=1
    for cleanup_ns in "$client" "$gateway" "$origin"; do
        if [ -e "/var/run/netns/$cleanup_ns" ]; then
            cleanup_attempts=3
            while [ -n "$(ip netns pids "$cleanup_ns")" ] && [ "$cleanup_attempts" -gt 0 ]; do
                cleanup_attempts=$((cleanup_attempts - 1))
                sleep 1
            done
            [ -z "$(ip netns pids "$cleanup_ns")" ] || cleanup_status=1
            ip netns delete "$cleanup_ns" || cleanup_status=1
        fi
    done
    if [ "$cleanup_status" -eq 0 ]; then
        pass isolated-namespaces-removed
    else
        printf 'ERROR namespace-cleanup-failed\n'
        exit "$cleanup_status"
    fi
    exit "$run_status"
}

request() {
    local url deadline
    url=$1 deadline=${2:-2}
    if [ "$#" -eq 3 ]; then set -- --interface "$3"; else set --; fi
    ip netns exec "$client" curl --disable --silent --fail --noproxy '*' --max-time "$deadline" "$@" "$url"
}

wait_origin() {
    expected=$1
    shift
    tries=10
    while [ "$tries" -gt 0 ]; do
        if [ "$(request "$1" 1)" = "$expected" ]; then return 0; fi
        tries=$((tries - 1))
        sleep 1
    done
    return 1
}

blocked() {
    code=0
    if [ "$#" -eq 2 ]; then
        request "$1" 1 "$2" >/dev/null || code=$?
    else
        request "$1" 1 >/dev/null || code=$?
    fi
    case "$code" in 7|28|52|56) return 0 ;; esac
    return 1
}

firewall() {
    firewall_program=$1
    shift
    ip netns exec "$gateway" "$firewall_program" -w 2 "$@"
}

redirect() {
    local operation protocol
    operation=$1
    for protocol in tcp udp; do
        firewall iptables -t mangle "$operation" PREROUTING -i edge -s "$client4" -m set --match-set "$selected4" dst \
            -p "$protocol" -j TPROXY --on-port 15444 --tproxy-mark "$mark" || return 1
        firewall ip6tables -t mangle "$operation" PREROUTING -i edge -s "$client6" -m set --match-set "$selected6" dst \
            -p "$protocol" -j TPROXY --on-port 15445 --tproxy-mark "$mark" || return 1
    done
}

plan_target() {
    local program table_name chain port protocol
    program=$1 table_name=$2 chain=$3 port=$4
    shift 4
    if [ "$table_name" = filter ]; then
        firewall "$program" -t "$table_name" -A "$chain" "$@" -j DROP
    else
        for protocol in tcp udp; do
            firewall "$program" -t "$table_name" -A "$chain" "$@" -p "$protocol" \
                -j TPROXY --on-port "$port" --tproxy-mark "$mark" || return 1
        done
    fi
}

plan_chain() {
    local action program table_name parent set_name lan port chain mode mac
    action=$1 program=$2 table_name=$3 parent=$4 set_name=$5 lan=$6 port=$7
    chain=realtest_plan
    set -- -i edge ! -d "$lan" -m addrtype --dst-type UNICAST -m set --match-set "$set_name" dst -j "$chain"
    if [ "$action" = remove ]; then
        if firewall "$program" -t "$table_name" -C "$parent" "$@" 2>/dev/null; then
            firewall "$program" -t "$table_name" -D "$parent" "$@" || return 1
        fi
        if firewall "$program" -t "$table_name" -S "$chain" >/dev/null 2>&1; then
            firewall "$program" -t "$table_name" -F "$chain" && firewall "$program" -t "$table_name" -X "$chain" || return 1
        fi
        return 0
    fi

    read -r mode || return 1
    case "$mode" in all|include|exclude) ;; *) return 1 ;; esac
    firewall "$program" -t "$table_name" -N "$chain" || return 1
    while IFS= read -r mac; do
        case "$mode" in
            include)
                plan_target "$program" "$table_name" "$chain" "$port" -m mac --mac-source "$mac" || return 1 ;;
            exclude)
                firewall "$program" -t "$table_name" -A "$chain" -m mac --mac-source "$mac" -j RETURN || return 1 ;;
            *) return 1 ;;
        esac
    done
    if [ "$mode" != include ]; then
        plan_target "$program" "$table_name" "$chain" "$port" || return 1
    fi
    firewall "$program" -t "$table_name" -I "$parent" "$@"
}

plan_scope() {
    local action fixture
    action=$1 fixture=$scratch/plan-$2
    plan_chain "$action" iptables filter FORWARD "$selected4" 192.0.2.0/29 15444 < "$fixture" &&
        plan_chain "$action" ip6tables filter FORWARD "$selected6" 2001:db8:61:1::/64 15445 < "$fixture" &&
        plan_chain "$action" iptables mangle PREROUTING "$selected4" 192.0.2.0/29 15444 < "$fixture" &&
        plan_chain "$action" ip6tables mangle PREROUTING "$selected6" 2001:db8:61:1::/64 15445 < "$fixture"
}

assert_direct_and_management() {
    [ "$(request "$direct_url4")" = "$token $client4" ] && \
    [ "$(request "$direct_url6")" = "$token $client6" ] && \
    [ "$(request "http://$management:18080/")" = "$token-gateway $client4" ]
}

assert_protected() {
    wait_origin "$token $protected4" "$protected_url4" &&
    wait_origin "$token $protected6" "$protected_url6"
}

assert_other_source() {
    [ "$(request "$protected_url4" 2 "$other4")" = "$token $other4" ] && \
    [ "$(request "$protected_url6" 2 "$other6")" = "$token $other6" ]
}

resolve() {
    ip netns exec "$client" "$scratch/helper" resolve "$1" 2>/dev/null
}

start_resolver() {
    start "$gateway" resolver "$resolver" --conf-file="$scratch/dnsmasq.conf"
    local tries
    tries=6
    while [ "$tries" -gt 0 ]; do
        if [ "$(resolve selected.policy.invalid.)" = "$protected4 $protected6" ]; then
            return 0
        fi
        tries=$((tries - 1))
        sleep 1
    done
    return 1
}

probe() {
    ip netns exec "$client" "$scratch/helper" probe "$1" "$2" "$token" "$scratch/fixture.crt"
}

assert_datagrams() {
    [ "$(probe udp "$1")" = "$token $3" ] && [ "$(probe udp "$2")" = "$token $4" ] || return 1
    for transport in dns-udp dns-tcp; do
        [ "$(probe "$transport" "$1")" = "$5" ] && [ "$(probe "$transport" "$2")" = "$5" ] || return 1
    done
}

assert_quic() {
    [ "$(probe quic "$1")" = "$token $3" ] && [ "$(probe quic "$2")" = "$token $4" ]
}

blocked_fixture() {
    probe_status=0
    probe "$1" "$2" >/dev/null || probe_status=$?
    [ "$probe_status" -eq 3 ]
}

blocked_protocol() {
    blocked_fixture "$1" "$protected4" &
    ipv4_probe=$!
    ipv6_failed=0
    blocked_fixture "$1" "$protected6" || ipv6_failed=1
    wait "$ipv4_probe" && [ "$ipv6_failed" -eq 0 ]
}

assert_blocked_datagrams() {
    for protocol in udp dns-udp dns-tcp; do
        blocked_protocol "$protocol" || return 1
    done
    assert_datagrams "$direct4" "$direct6" "$client4" "$client6" "$dns_direct"
}

lease_control() {
    action=$1
    if [ "$lease_kind" = split ]; then
        set -- "$scratch/lease" edge 192.0.2.0/29 "$management" 15444 15355 "$token" 24 "$resolver"
    elif [ "$lease_kind" = tv ]; then
        set -- "$scratch/lease" edge "$other4" "$fixture_mac" 192.0.2.0/29 15446 15447 "$token" 22
    else
        set -- "$scratch/lease" edge "$other4" "$direct4" 18080 "$management" 18080 "$token" 12
    fi
    if [ "$action" = watch ]; then
        ip netns exec "$gateway" "$scratch/helper" watch-lease "$@"
    else
        ip netns exec "$gateway" sh "$scratch/lease.sh" "$action" "$@"
    fi
}

wait_lease() {
    expected_state=$1
    seconds=$2
    while [ "$seconds" -gt 0 ]; do
        if [ -r "$scratch/lease/state" ] && [ "$(cat "$scratch/lease/state")" = "$expected_state" ]; then
            return 0
        fi
        seconds=$((seconds - 1))
        sleep 1
    done
    return 1
}

stock_policy() {
    local family address destinations
    family=$1 address=$2 destinations=$3
    ip -n "$gateway" "-$family" route add "$destinations" dev uplink table 190
    ip -n "$gateway" "-$family" rule add pref 11900 fwmark 0x2000/0xf000 lookup 190
    local firewall_command=iptables
    if [ "$family" -eq 6 ]; then firewall_command=ip6tables; fi
    firewall "$firewall_command" -t mangle -A PREROUTING -i edge -s "$address" -d "$destinations" \
        -j MARK --set-xmark 0x2000/0xf000
}

source_route_guard() {
    local family address lan
    family=$1 address=$2 lan=$3
    ip -n "$gateway" "-$family" route add unreachable default table 191
    ip -n "$gateway" "-$family" route add throw "$lan" table 191
    ip -n "$gateway" "-$family" rule add pref 11800 iif edge from "$address" lookup 191
}

route_entire_source() {
    local operation protocol
    operation=$1
    for protocol in tcp udp; do
        firewall iptables -t mangle "$operation" PREROUTING -i edge -s "$other4" ! -d 192.0.2.0/29 \
            -m addrtype --dst-type UNICAST -p "$protocol" -j TPROXY --on-port 15444 --tproxy-mark "$mark" || return 1
        firewall ip6tables -t mangle "$operation" PREROUTING -i edge -s "$other6" ! -d 2001:db8:61:1::/64 \
            -m addrtype --dst-type UNICAST -p "$protocol" -j TPROXY --on-port 15445 --tproxy-mark "$mark" || return 1
    done
}

if [ "$mode" = panel-worker ] || [ "$mode" = panel-runtime ]; then
    . "$scratch/panel-tunnel.sh"
fi
if [ "$mode" = panel-worker ]; then
    panel_worker "$4" "$5" "$6"
    exit
fi

trap cleanup EXIT
trap 'exit 1' HUP INT TERM
for namespace in "$client" "$gateway" "$origin"; do
    ip netns add "$namespace" || fail create-namespace
    ip -n "$namespace" link set lo up || fail loopback
done
ip -n "$gateway" link add edge type veth peer name client0 netns "$client" || fail veth-client
ip -n "$gateway" link add uplink type veth peer name origin0 netns "$origin" || fail veth-origin
ip -n "$client" link set client0 address 02:00:00:00:00:02 || fail fixture-mac

for entry in "$gateway edge" "$gateway uplink" "$client client0" "$origin origin0"; do
    set -- $entry
    ip -n "$1" link set "$2" up || fail link-up
done
ip -n "$client" -4 address add "$client4/29" dev client0
ip -n "$client" -4 address add "$other4/29" dev client0 preferred_lft 0
ip -n "$client" -6 address add "$client6/64" dev client0 nodad
ip -n "$client" -6 address add "$other6/64" dev client0 nodad preferred_lft 0
ip -n "$gateway" -4 address add "$management/29" dev edge
ip -n "$gateway" -6 address add 2001:db8:61:1::1/64 dev edge nodad
ip -n "$gateway" -4 address add 198.51.100.1/29 dev uplink
ip -n "$gateway" -6 address add 2001:db8:61:2::1/64 dev uplink nodad
ip -n "$origin" -4 address add "$protected4/29" dev origin0
ip -n "$origin" -4 address add "$direct4/29" dev origin0
ip -n "$origin" -6 address add "$protected6/64" dev origin0 nodad
ip -n "$origin" -6 address add "$direct6/64" dev origin0 nodad
ip -n "$client" -4 route add default via "$management"
ip -n "$client" -6 route add default via 2001:db8:61:1::1
ip -n "$origin" -4 route add 192.0.2.0/29 via 198.51.100.1
ip -n "$origin" -6 route add 2001:db8:61:1::/64 via 2001:db8:61:2::1
ip netns exec "$gateway" sysctl -qw net.ipv4.ip_forward=1 || fail ipv4-forwarding
ip netns exec "$gateway" sysctl -qw net.ipv6.conf.all.forwarding=1 || fail ipv6-forwarding
pass isolated-client-created

start "$origin" origin "$scratch/helper" origin "$token" "$scratch/fixture.crt"
start "$gateway" management "$scratch/helper" management "$token-gateway"
protected_url4="http://$protected4:18080/"
protected_url6="http://[$protected6]:18080/"
direct_url4="http://$direct4:18080/"
direct_url6="http://[$direct6]:18080/"
wait_origin "$token $client4" "$protected_url4" || fail ipv4-routing-baseline
wait_origin "$token $client6" "$protected_url6" || fail ipv6-routing-baseline
assert_direct_and_management || fail direct-baseline
pass direct-path-baseline
assert_datagrams "$protected4" "$protected6" "$client4" "$client6" "$dns_direct" &&
    assert_datagrams "$direct4" "$direct6" "$client4" "$client6" "$dns_direct" || fail datagram-baseline
pass udp-dns-direct-baseline
assert_quic "$protected4" "$protected6" "$client4" "$client6" &&
    assert_quic "$direct4" "$direct6" "$client4" "$client6" || fail quic-baseline
pass http3-direct-baseline

ip netns exec "$gateway" ipset create "$selected4" hash:net family inet || fail ipv4-ipset
ip netns exec "$gateway" ipset create "$selected6" hash:net family inet6 || fail ipv6-ipset
cat > "$scratch/dnsmasq.conf" <<EOF
keep-in-foreground
user=root
no-resolv
no-hosts
no-poll
bind-interfaces
listen-address=$management,$management6
pid-file=$scratch/dnsmasq.pid
log-facility=-
server=$direct4
EOF
while read -r kind destination; do
    case "$kind" in
        domain) printf 'ipset=/%s/%s,%s\n' "$destination" "$selected4" "$selected6" >> "$scratch/dnsmasq.conf" ;;
        ipv4) ip netns exec "$gateway" ipset add "$selected4" "$destination" || fail ipv4-static-entry ;;
        ipv6) ip netns exec "$gateway" ipset add "$selected6" "$destination" || fail ipv6-static-entry ;;
        *) fail split-list-type ;;
    esac
done < "$scratch/plan-destinations"
ip netns exec "$gateway" "$resolver" --test --conf-file="$scratch/dnsmasq.conf" || fail saved-plan-dnsmasq-config
if [ "$mode" != panel-runtime ]; then
    firewall iptables -A FORWARD -i edge -s "$client4" -m set --match-set "$selected4" dst -j DROP || fail ipv4-guard
    firewall ip6tables -A FORWARD -i edge -s "$client6" -m set --match-set "$selected6" dst -j DROP || fail ipv6-guard
fi
start_resolver || fail selected-dns-resolution
[ "$(resolve direct.policy.invalid.)" = "$direct4 $direct6" ] || fail direct-dns-resolution
ip netns exec "$gateway" ipset test "$selected4" "$protected4" >/dev/null 2>&1 || fail ipv4-dns-ipset
ip netns exec "$gateway" ipset test "$selected6" "$protected6" >/dev/null 2>&1 || fail ipv6-dns-ipset
pass classified-domain-ipv4-ipv6
for entry in "$selected4 198.51.100.5 $direct4" "$selected6 2001:db8:61:2::5 $direct6"; do
    set -- $entry
    ip netns exec "$gateway" ipset test "$1" "$2" >/dev/null 2>&1 || fail saved-plan-static-entry
    if ip netns exec "$gateway" ipset test "$1" "$3" >/dev/null 2>&1; then fail saved-plan-disabled-entry; fi
done
pass saved-plan-ipsets
if [ "$mode" = panel-runtime ]; then
    panel_trial
    exit
fi
ip -n "$gateway" -4 rule add pref 11700 fwmark "$mark" lookup "$table"
ip -n "$gateway" -6 rule add pref 11700 fwmark "$mark" lookup "$table"
ip -n "$gateway" -4 route add local 0.0.0.0/0 dev lo table "$table"
ip -n "$gateway" -6 route add local ::/0 dev lo table "$table"
redirect -A || fail tproxy-redirect
blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail blocked-before-start
pass startup-guard-ipv4-ipv6
assert_blocked_datagrams || fail datagrams-before-start
pass udp-dns-guard-before-start
assert_other_source || fail unselected-source
pass selected-source-only

start "$origin" xray-server "$scratch/xray" run -c "$scratch/server.json"
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client.json"
assert_protected && assert_direct_and_management || fail reality-routing
pass reality-routes-ipv4-ipv6
assert_datagrams "$protected4" "$protected6" "$protected4" "$protected6" "$dns_proxy" &&
    assert_datagrams "$direct4" "$direct6" "$client4" "$client6" "$dns_direct" || fail reality-datagram-routing
pass udp-dns-through-reality
blocked_protocol quic && assert_quic "$direct4" "$direct6" "$client4" "$client6" || fail quic-default-vision
pass vision-default-quic-blocked

stop "$gateway" xray-client "$scratch/xray" KILL || fail test-xray-stop
blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail crash-guard
pass crash-guard-ipv4-ipv6
assert_blocked_datagrams || fail datagram-crash-guard
pass udp-dns-crash-guard

stop "$gateway" resolver "$resolver" TERM || fail resolver-stop
blocked "$protected_url4" && blocked "$protected_url6" && assert_other_source || fail cached-guard-no-resolver
start_resolver || fail resolver-restart
blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail cached-guard-after-resolver
pass domain-guard-through-resolver-restart

redirect -D || fail redirect-removal
firewall iptables -Z FORWARD
firewall ip6tables -Z FORWARD
blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail guard-without-tproxy
assert_blocked_datagrams || fail datagram-guard-without-tproxy
for firewall_command in iptables ip6tables; do
    firewall "$firewall_command" -n -x -v -L FORWARD | awk '$3 == "DROP" && $1 > 0 { found = 1 } END { exit !found }' \
        || fail guard-counters
done
pass forward-guard-without-redirect
pass udp-dns-guard-without-redirect

redirect -A || fail redirect-restart
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client.json"
assert_protected && assert_direct_and_management || fail reality-recovery
pass route-recovery-ipv4-ipv6
assert_datagrams "$protected4" "$protected6" "$protected4" "$protected6" "$dns_proxy" || fail reality-datagram-recovery
pass udp-dns-recovery

stop "$gateway" xray-client "$scratch/xray" TERM || fail test-xray-stop
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client-quic.json"
assert_protected || fail quic-profile-readiness
assert_quic "$protected4" "$protected6" "$protected4" "$protected6" &&
    assert_quic "$direct4" "$direct6" "$client4" "$client6" || fail reality-quic-routing
pass http3-through-reality

redirect -D || fail selected-redirect-removal
firewall iptables -D FORWARD -i edge -s "$client4" -m set --match-set "$selected4" dst -j DROP || fail selected-ipv4-guard-removal
firewall ip6tables -D FORWARD -i edge -s "$client6" -m set --match-set "$selected6" dst -j DROP || fail selected-ipv6-guard-removal

for scope in include-selected exclude-other; do
    plan_scope apply "$scope" || fail saved-plan-mac-apply
    assert_protected && assert_direct_and_management || fail saved-plan-mac-proxy
    plan_scope remove "$scope" || fail saved-plan-mac-remove
done
for scope in include-other exclude-selected; do
    plan_scope apply "$scope" || fail saved-plan-mac-apply
    [ "$(request "$protected_url4")" = "$token $client4" ] && \
        [ "$(request "$protected_url6")" = "$token $client6" ] && \
        assert_direct_and_management || fail saved-plan-mac-bypass
    plan_scope remove "$scope" || fail saved-plan-mac-remove
done
pass saved-plan-mac-include
pass saved-plan-mac-exclude

plan_scope apply all || fail split-plan-apply
[ "$(request "$protected_url4" 2 "$other4")" = "$token $protected4" ] &&
    [ "$(request "$protected_url6" 2 "$other6")" = "$token $protected6" ] &&
    [ "$(request "$direct_url4" 2 "$other4")" = "$token $other4" ] &&
    [ "$(request "$direct_url6" 2 "$other6")" = "$token $other6" ] &&
    [ "$(request "http://$management:18080/" 2 "$other4")" = "$token-gateway $other4" ] &&
    assert_protected && assert_direct_and_management || fail split-multiple-client-routing
pass split-destinations-for-both-clients

stop "$gateway" xray-client "$scratch/xray" KILL || fail test-xray-stop
blocked "$protected_url4" "$other4" && blocked "$protected_url6" "$other6" &&
    [ "$(request "$direct_url4" 2 "$other4")" = "$token $other4" ] &&
    [ "$(request "$direct_url6" 2 "$other6")" = "$token $other6" ] || fail split-multiple-client-crash-guard
pass split-protection-for-both-clients
plan_scope remove all || fail split-plan-removal
for scope in include-selected exclude-other; do
    plan_scope apply "$scope" || fail saved-plan-mac-guard-apply
    blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail saved-plan-mac-guard
    plan_scope remove "$scope" || fail saved-plan-mac-guard-remove
done
pass saved-plan-mac-guard
redirect -A || fail selected-redirect-restore
firewall iptables -A FORWARD -i edge -s "$client4" -m set --match-set "$selected4" dst -j DROP || fail selected-ipv4-guard-restore
firewall ip6tables -A FORWARD -i edge -s "$client6" -m set --match-set "$selected6" dst -j DROP || fail selected-ipv6-guard-restore
assert_other_source || fail split-removal-other-source
pass split-multiple-client-rollback
blocked_protocol quic && assert_quic "$direct4" "$direct6" "$client4" "$client6" &&
    assert_direct_and_management || fail quic-crash-guard
pass http3-crash-guard

mkdir "$scratch/lease"
mkfifo "$scratch/lease/hold"
lease_control watch || fail lease-watchdog-start
wait_lease armed 5 || fail lease-watchdog-arm
(
    lease_control apply || exit 1
    read -r unused < "$scratch/lease/hold"
) &
lease_installer=$!
wait_lease active 5 || fail lease-apply
[ "$(request "$direct_url4" 2 "$other4")" = "$token-gateway $other4" ] && \
    [ "$(request "$direct_url4")" = "$token $client4" ] || fail lease-scope
blocked "http://$management:18080/" || fail lease-listener-unprotected
pass leased-rule-source-scope
kill -KILL "$lease_installer" || fail lease-simulated-disconnect
wait "$lease_installer" 2>/dev/null || :
lease_installer=
wait_lease reverted 18 || fail lease-timeout
[ "$(request "$direct_url4" 2 "$other4")" = "$token $other4" ] && \
    assert_direct_and_management || fail lease-routing-restoration
sleep 1
pass lease-rollback-after-installer-exit

stock_policy 4 "$other4" 198.51.100.0/29
stock_policy 6 "$other6" 2001:db8:61:2::/64
assert_other_source || fail stock-policy-baseline
pass alternative-policy-baseline
source_route_guard 4 "$other4" 192.0.2.0/29
source_route_guard 6 "$other6" 2001:db8:61:1::/64
blocked "$protected_url4" "$other4" && blocked "$protected_url6" "$other6" || fail source-guard-before-proxy
route_entire_source -I || fail source-tproxy
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client.json"
assert_protected || fail source-proxy-readiness
[ "$(request "$protected_url4" 2 "$other4")" = "$token $protected4" ] && \
    [ "$(request "$protected_url6" 2 "$other6")" = "$token $protected6" ] && \
    [ "$(request "$direct_url4" 2 "$other4")" = "$token $protected4" ] && \
    [ "$(request "$direct_url6" 2 "$other6")" = "$token $protected6" ] && \
    [ "$(request "http://$management:18080/" 2 "$other4")" = "$token-gateway $other4" ] && \
    assert_direct_and_management || fail whole-source-via-reality
pass whole-source-via-reality
stop "$gateway" xray-client "$scratch/xray" KILL || fail source-proxy-stop
blocked "$direct_url4" "$other4" && blocked "$direct_url6" "$other6" || fail source-crash-guard
route_entire_source -D || fail source-tproxy-removal
blocked "$protected_url4" "$other4" && blocked "$protected_url6" "$other6" && \
    blocked "$direct_url4" "$other4" && blocked "$direct_url6" "$other6" && \
    assert_direct_and_management || fail source-guard-without-redirect
pass no-alternative-route-without-reality
ip -n "$gateway" -4 rule del pref 11800 iif edge from "$other4" lookup 191
ip -n "$gateway" -6 rule del pref 11800 iif edge from "$other6" lookup 191
assert_other_source || fail alternative-policy-restoration
pass alternative-route-restored

mv "$scratch/lease" "$scratch/tcp-lease"
cp "$scratch/tv-policy.sh" "$scratch/lease.sh"
mkdir "$scratch/lease"
lease_kind=tv
: > "$scratch/lease/tcp-only"
fixture_mac=$(ip -n "$client" -o link show dev client0 | awk '
    {for (i = 1; i < NF; i++) if ($i == "link/ether") {print $(i+1); exit}}
')
ip -n "$client" -4 route change 192.0.2.0/29 dev client0 src "$other4"
lease_control watch || fail tv-watch
wait_lease armed 5 || fail tv-watch-arm
lease_control prepare || fail tv-prepare
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client-tv.json"
sleep 1
cp "$scratch/xray-client.pid" "$scratch/lease/xray.pid"
lease_control apply || fail tv-apply
[ "$(request "$protected_url4" 2 "$other4")" = "$token $protected4" ] && \
    [ "$(request "$direct_url4" 2 "$other4")" = "$token $protected4" ] && \
    [ "$(request "$direct_url4" 2 "$client4")" = "$token $client4" ] && \
    [ "$(request "http://$management:18080/" 2 "$other4")" = "$token-gateway $other4" ] || fail tv-ipv4-routing
for protocol in udp tcp; do
    [ "$(ip netns exec "$client" "$scratch/helper" resolve-origin "$protocol")" = "$dns_proxy" ] || fail tv-dns-routing
done
pass tv-ipv4-and-dns-via-reality
ip -n "$client" -4 route add "$protected4/32" via "$management" src "$other4"
blocked_fixture quic "$protected4" || fail tv-udp443-block
ip -n "$client" -4 route del "$protected4/32" via "$management" src "$other4"
firewall iptables -n -x -v -L INPUT | awk -v tag="glinet-reality-tv-$token" '
    $3 == "REJECT" && $4 == "udp" && $1 > 0 && index($0, tag) { found=1 }
    END {exit !found}
' || fail tv-udp443-reject-counter
pass tv-udp443-fast-reject
stop "$gateway" xray-client "$scratch/xray" KILL || fail tv-xray-stop
blocked "$direct_url4" "$other4" && blocked "$protected_url6" "$other6" || fail tv-source-guard
if ip netns exec "$client" "$scratch/helper" resolve-origin udp >/dev/null 2>&1; then fail tv-dns-fallback; fi
pass tv-fail-closed
wait_lease reverted 26 || fail tv-timeout
ip -n "$client" -4 route change 192.0.2.0/29 dev client0 src "$client4"
assert_other_source && assert_direct_and_management || fail tv-network-restoration
sleep 1
pass tv-lease-restored

mv "$scratch/lease" "$scratch/tv-lease"
cp "$scratch/split-policy.sh" "$scratch/lease.sh"
mkdir "$scratch/lease"
lease_kind=split
split_set=glr_$token
printf '%s %s\n' "$client4" uplink > "$scratch/lease/media-peer"
cat > "$scratch/classifier.conf" <<EOF
keep-in-foreground
user=root
no-resolv
no-hosts
no-poll
bind-interfaces
cache-size=0
listen-address=$management,127.0.0.1
port=15355
log-facility=-
server=$management#53
ipset=/selected.policy.invalid/$split_set
EOF
lease_control watch || fail split-live-watch
wait_lease armed 5 || fail split-live-arm
lease_control prepare || fail split-live-prepare
start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client-quic.json"
start "$gateway" classifier "$resolver" --conf-file="$scratch/classifier.conf"
sleep 1
cp "$scratch/xray-client.pid" "$scratch/lease/xray.pid"
cp "$scratch/classifier.pid" "$scratch/lease/classifier.pid"
lease_control apply || fail split-live-apply
[ "$(resolve selected.policy.invalid.)" = "$protected4 $protected6" ] &&
    [ "$(resolve direct.policy.invalid.)" = "$direct4 $direct6" ] &&
    ip netns exec "$gateway" ipset test "$split_set" "$protected4" >/dev/null 2>&1 || fail split-live-dns
pass split-lease-classifies-dns
for source in "$client4" "$other4"; do
    [ "$(request "$protected_url4" 2 "$source")" = "$token $protected4" ] &&
        [ "$(request "$direct_url4" 2 "$source")" = "$token $source" ] || fail split-live-route
done
[ "$(request "http://$management:18080/" 2 "$other4")" = "$token-gateway $other4" ] || fail split-live-management
pass split-lease-two-clients
[ "$(probe quic "$protected4")" = "$token $protected4" ] &&
    [ "$(probe quic "$direct4")" = "$token $client4" ] || fail split-media-paths
stop "$gateway" xray-client "$scratch/xray" KILL || fail split-live-proxy-stop
blocked "$protected_url4" "$other4" && [ "$(request "$direct_url4" 2 "$other4")" = "$token $other4" ] || fail split-live-fail-closed
lease_control revert || [ "$(cat "$scratch/lease/state")" = active ] || fail split-live-revert
tries=5
while [ "$(cat "$scratch/lease/state")" != reverted ]; do
    tries=$((tries - 1))
    [ "$tries" -gt 0 ] || fail split-live-revert
    sleep 1
    lease_control revert || :
done
awk -v protected="$protected4" -v direct="$direct4" '
    $1 == "MEDIA" && $2 == "reality" && $3 == protected && $4 > 0 && $5 > 1500 { proxied=1 }
    $1 == "MEDIA" && $2 == "direct" && $3 == direct && $4 > 0 && $5 > 1500 { bypass=1 }
    $1 == "MEDIA" && (($2 == "reality" && $3 == direct) || ($2 == "direct" && $3 == protected)) { swapped=1 }
    END { exit !(proxied && bypass && !swapped) }
' "$scratch/lease/media-snapshot" || fail split-media-counters
pass split-media-path-counters
assert_other_source && assert_direct_and_management || fail split-live-restoration
pass split-lease-restored
