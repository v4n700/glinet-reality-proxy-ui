# Invoked after guard-packets has prepared isolated client, gateway and WAN namespaces.
set -eu
lan_policy=${REALITY_TEST_PACKET_POLICY:?required}
test_executable=${REALITY_TEST_PACKET_BINARY:?required}
guard_work=$work/guard-dns
mkdir -m 0700 "$guard_work"
cp "$work/source" "$work/destinations" "$work/domain-alias-pool" "$guard_work/"
: > "$work/guard-domain-dns"

guard_dns() {
    ip netns exec gateway /bin/sh -eu -c '
        . "$1"
        shift
        iptables() { iptables-legacy "$@"; }
        lan_guard_dns "$@"
    ' guard-dns "$lan_policy" "$1" "$guard_work" br-lan 192.0.2.1 22000 0123456789abcdef01234567 192.0.2.0/24
}

apply_policy() {
    ip netns exec gateway /bin/sh -eu -c '
        . "$1"
        shift
        iptables() { iptables-legacy "$@"; }
        lan_work=$1
        lan_subnet4=192.0.2.0/24
        lan_address4=192.0.2.1
        lan_address6=
        lan_device=br-lan
        lan_proxy4=22000
        lan_xray_dns_port=22001
        lan_dns_port=22003
        lan_set4=glr_fixture
        lan_tag=gr_fixture
        lan_priority=10
        lan_table=1800
        lan_mark=0x80/0x80
        lan_dnsmasq=$(command -v dnsmasq)
        case "$2" in
            prepare) lan_preflight && lan_dns_config && lan_prepare ;;
            apply)
                if ! lan_activate || ! lan_record_firewall "$lan_work/guard.undo" "$lan_work/active.undo" ||
                    ! lan_check_policy_routes; then
                    lan_policy_rules 4
                    lan_policy_routes 4
                    ip -N -4 rule show
                    ip -N -4 route show table all
                    ipset save "$lan_set4"
                    cat "$lan_work/guard.undo" "$lan_work/active.undo"
                    lan_owned_iptables
                    exit 1
                fi ;;
            check) lan_check_firewall && lan_check_policy_routes ;;
            undo) lan_undo "$lan_work/active.undo" && lan_undo "$lan_work/guard.undo" && lan_check_released ;;
            *) exit 2 ;;
        esac
    ' lan-policy "$lan_policy" "$work" "$1"
}
lookup() {
    answer=$(ip netns exec client timeout 4 nslookup -type=A "$1" 192.0.2.1) || return 1
    printf '%s\n' "$answer" | awk '/^Address: / && $2 !~ /:/ { address=$2 } END { if (address=="") exit 1; print address }'
}
http_marker() {
    ip netns exec client wget -q -T 2 -O - "http://$1:18080/"
}

REALITY_TEST_PACKET_ORIGIN=1 ip netns exec wan "$test_executable" -test.run '^TestPacketHTTPFixture$' &
origin_pid=$!
ip netns exec gateway dnsmasq --keep-in-foreground --no-resolv --no-hosts --bind-interfaces \
    --listen-address=192.0.2.1 --address=/protected.example/198.51.100.11 \
    --address=/ordinary.example/198.51.100.11 > "$work/stock-dns.log" 2>&1 &
stock_pid=$!
core_pid=
classifier_pid=
cleanup_domain_fixture() {
    result=$?
    kill "$origin_pid" "$stock_pid" ${core_pid:+"$core_pid"} ${classifier_pid:+"$classifier_pid"} 2>/dev/null || :
    if [ "$result" -ne 0 ]; then
        for log in "$work/stock-dns.log" "$work/classifier.log" "$work/xray.log" "$work/replacement.log"; do
            [ ! -f "$log" ] || cat "$log" >&2
        done
    fi
}
trap cleanup_domain_fixture EXIT
sleep 1
[ "$(lookup protected.example)" = "$ordinary4" ]
[ "$(lookup ordinary.example)" = "$ordinary4" ]
[ "$(http_marker "$ordinary4")" = direct ]

ip netns exec gateway nft -f "$work/guard.nft"
guard_dns prepare
ip netns exec gateway dnsmasq --conf-file="$guard_work/dnsmasq.conf" > "$work/classifier.log" 2>&1 &
classifier_pid=$!
REALITY_TEST_PACKET_CLASSIFIER=1 REALITY_TEST_PACKET_LISTENER_PID=$classifier_pid \
    ip netns exec gateway "$test_executable" -test.run '^TestPacketListenerOwnership$'
REALITY_TEST_PACKET_GUARD_PROBE=1 ip netns exec gateway "$test_executable" -test.run '^TestPacketGuardDNSProbe$'
awk -v wanted="$(id -u dnsmasq)" '$1=="Uid:" && $3==wanted && wanted!=0 { ok=1 } END { exit !ok }' "/proc/$classifier_pid/status"
guard_dns apply
[ "$(lookup ordinary.example)" = "$ordinary4" ]
if lookup protected.example; then
    printf 'listed query reached the stock resolver before Xray started\n' >&2
    exit 1
fi
printf 'PASS stock DNS works before Xray starts while listed names stay blocked\n'

apply_policy prepare
ip netns exec gateway "$REALITY_TEST_PACKET_XRAY" run -c "$work/xray.json" > "$work/xray.log" 2>&1 &
core_pid=$!
REALITY_TEST_PACKET_LISTENER_PID=$core_pid ip netns exec gateway "$test_executable" -test.run '^TestPacketListenerOwnership$'
sleep 1
apply_policy apply
cached=$(lookup protected.example)
case "$cached" in 198.18.*|198.19.*) ;; *) printf 'unexpected DNS alias %s\n' "$cached" >&2; exit 1 ;; esac
ip -n wan address replace "$cached/32" dev lo
[ "$(lookup ordinary.example)" = "$ordinary4" ]
[ "$(http_marker "$ordinary4")" = direct ]
[ "$(http_marker "$cached")" = tproxy ]
printf 'PASS shared origin IP stays direct for the ordinary domain, listed domain uses TPROXY\n'

apply_policy check
ip netns exec gateway ipset del glr_fixture 198.18.0.0/15
if apply_policy check || http_marker "$cached"; then
    printf 'missing destination escaped verification or the independent guard\n' >&2
    exit 1
fi
ip netns exec gateway ipset add glr_fixture 198.18.0.0/15
apply_policy check
printf 'PASS missing destination detected while the independent guard retained protection\n'

ip -n gateway -4 rule add pref 1600 fwmark 0x80/0x80 lookup main
if apply_policy check; then
    printf 'conflicting mark use escaped verification\n' >&2
    exit 1
fi
ip -n gateway -4 rule del pref 1600 fwmark 0x80/0x80 lookup main
apply_policy check

ip netns exec gateway iptables-legacy -w -t mangle -D gr_fixture -m mac --mac-source 02:00:00:00:00:01 \
    -p udp -j TPROXY --on-ip 127.0.0.1 --on-port 22000 --tproxy-mark 0x80/0x80
if apply_policy check; then
    printf 'missing inner TPROXY rule escaped verification\n' >&2
    exit 1
fi
ip netns exec gateway iptables-legacy -w -t mangle -A gr_fixture -m mac --mac-source 02:00:00:00:00:01 \
    -p udp -j TPROXY --on-ip 127.0.0.1 --on-port 22000 --tproxy-mark 0x80/0x80
apply_policy check
printf 'PASS partial TPROXY rule loss detected with the PREROUTING hook still present\n'

kill -KILL "$core_pid"
wait "$core_pid" || :
core_pid=
if http_marker "$cached"; then
    printf 'cached destination leaked while Xray was down\n' >&2
    exit 1
fi
[ "$(lookup ordinary.example)" = "$ordinary4" ]
ip netns exec gateway iptables-legacy -w -t mangle -F gr_fixture
ip -n gateway -4 rule add pref 10 from 192.0.2.31/32 lookup main
ip -n gateway -4 route add blackhole 198.51.100.77/32 table 1800
if apply_policy check; then
    printf 'conflicting policy routing escaped verification\n' >&2
    exit 1
fi
apply_policy undo
ip -n gateway -4 rule show pref 10 | grep -q 'from 192.0.2.31 lookup main'
ip -n gateway -4 route show table 1800 | grep -q '^blackhole 198.51.100.77'
if apply_policy prepare; then
    printf 'unowned entries did not reserve the routing slot\n' >&2
    exit 1
fi
ip -n gateway -4 rule del pref 10 from 192.0.2.31/32 lookup main
ip -n gateway -4 route del blackhole 198.51.100.77/32 table 1800
printf 'PASS rollback preserved the unrelated rule and route in the same routing slot\n'
guard_dns check
if http_marker "$cached"; then
    printf 'cached destination leaked after undo\n' >&2
    exit 1
fi
[ "$(http_marker "$(lookup ordinary.example)")" = direct ]
if lookup protected.example; then
    printf 'listed query reached the stock resolver after Xray exited\n' >&2
    exit 1
fi
printf 'PASS ordinary DNS and direct traffic survive Xray exit and rollback; listed DNS and cached alias stay blocked\n'

apply_policy prepare
ip netns exec gateway "$REALITY_TEST_PACKET_XRAY" run -c "$work/xray-replacement.json" > "$work/replacement.log" 2>&1 &
core_pid=$!
[ "$(http_marker "$(lookup ordinary.example)")" = direct ]
sleep 1
apply_policy apply
new_alias=$(lookup protected.example)
case "$new_alias" in 198.18.*|198.19.*) ;; *) printf 'unexpected replacement DNS alias %s\n' "$new_alias" >&2; exit 1 ;; esac
[ "$(http_marker "$new_alias")" = replacement ]
if [ "$new_alias" != "$cached" ] && http_marker "$cached"; then
    printf 'stale alias reached the origin after switching profiles\n' >&2
    exit 1
fi
[ "$(http_marker "$(lookup ordinary.example)")" = direct ]
guard_dns check
kill "$core_pid"
wait "$core_pid" || :
core_pid=
apply_policy undo
printf 'PASS replacement uses the same protected scope and the existing ordinary DNS service\n'

ip netns exec gateway iptables-legacy -w -t nat -F gd_0123456789abcdef01234567u
if guard_dns check; then
    printf 'missing inner DNS redirect escaped verification\n' >&2
    exit 1
fi
guard_dns revert
guard_dns prepare
guard_dns apply
[ "$(lookup ordinary.example)" = "$ordinary4" ]
if lookup protected.example; then
    printf 'listed query reached the stock resolver after DNS rules were restored\n' >&2
    exit 1
fi
printf 'PASS restoring the DNS rules keeps listed queries protected\n'

guard_dns revert
ip netns exec gateway nft -f "$work/release.nft"
[ "$(lookup ordinary.example)" = "$ordinary4" ]
[ "$(lookup protected.example)" = "$ordinary4" ]
[ "$(http_marker "$cached")" = direct ]
printf 'PASS explicit release restores stock DNS and forwarding\n'
