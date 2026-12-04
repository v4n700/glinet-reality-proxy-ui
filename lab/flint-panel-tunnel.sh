# Executed only by the isolated netns lab.

lan_tag=gr_$token
lan_set4=g4_$token
lan_set6=g6_$token
lan_device=edge
lan_address4=$management
lan_address6=$management6
lan_subnet4=192.0.2.0/29
lan_subnet6=2001:db8:61:1::/64
lan_dns_port=15355
lan_xray_dns_port=15448
lan_proxy4=15444
lan_proxy6=15445
lan_mark=$mark
lan_priority=11700
lan_table=$table
lan_dnsmasq=$resolver
. "$scratch/lan-policy.sh"

panel_worker_cleanup() {
    local status clean
    status=$?
    clean=yes
    trap - EXIT
    trap '' HUP INT TERM
    if [ -f "$lan_work/active.undo" ]; then
        lan_undo "$lan_work/active.undo" && lan_clear_dns || clean=no
    fi
    stop "$gateway" panel-xray "$scratch/xray" TERM || clean=no
    stop "$gateway" panel-classifier "$lan_dnsmasq" TERM || clean=no
    if [ "$clean" = yes ] && lan_undo "$lan_work/guard.undo"; then
        printf 'released\n' || :
    else
        status=1
    fi
    exit "$status"
}

panel_owner_alive() {
    [ "$(awk '$1 == "PPid:" {print $2}' "/proc/$$/status")" = "$owner" ]
}

panel_worker() {
    local work expected current competing pid attempt owner
    work=$1 expected=$2 owner=$3 lan_work=$1
    panel_owner_alive || exit 1
    current=$(readlink /proc/self/ns/net)
    [ "$current" = "$expected" ] &&
        [ "$current" = "$(ip netns exec "$gateway" readlink /proc/self/ns/net)" ] &&
        [ "$current" != "$(ip netns exec "$client" readlink /proc/self/ns/net)" ] || exit 1
    cmp -s "$work/destinations" "$scratch/plan-destinations" || exit 1

    if ! competing=$(ip -4 rule show pref 11900); then
        printf 'stock-vpn-unknown\n'
        exit 1
    elif [ -n "$competing" ]; then
        printf 'stock-vpn-active\n'
        exit 1
    fi
    lan_preflight || exit 1
    lan_dns_config >&2 || exit 1

    protected_url4="http://$protected4:18080/"
    protected_url6="http://[$protected6]:18080/"
    direct_url4="http://$direct4:18080/"
    direct_url6="http://[$direct6]:18080/"
    trap panel_worker_cleanup EXIT
    trap 'exit 0' HUP INT TERM
    trap '' PIPE
    printf 'applying\n' || exit 1
    lan_prepare || exit 1
    start "$gateway" panel-xray "$scratch/xray" run -c "$work/xray.json"
    start "$gateway" panel-classifier "$lan_dnsmasq" --conf-file="$lan_work/dnsmasq.conf"
    lan_activate || exit 1
    for attempt in 1 2 3; do
        panel_owner_alive || exit 0
        # A domain's addresses must enter the owned sets before probing them.
        if [ "$(panel_dns 4 udp private 53)" = "$protected4 $protected6" ] &&
           [ "$(request "$protected_url4" 1)" = "$token $protected4" ] &&
           [ "$(request "$protected_url6" 1)" = "$token $protected6" ] &&
           assert_direct_and_management; then
            break
        fi
        [ "$attempt" -lt 3 ] || exit 1
    done
    read -r pid < "$scratch/panel-xray.pid" || exit 1
    printf 'connected\n' || exit 1
    while panel_owner_alive && [ "$(readlink "/proc/$pid/exe" 2>/dev/null || :)" = "$scratch/xray" ]; do
        sleep 1
    done
    if panel_owner_alive; then
        printf 'blocked\n' || exit 1
        while panel_owner_alive; do sleep 1; done
    fi
}

panel_dns() {
    ip netns exec "$client" "$scratch/helper" resolve-lan "$@" 2>/dev/null
}

panel_request() {
    "$scratch/manager" lab-tunnel-request "$scratch" "$1"
}

panel_wait() {
    local expected attempts reply actual
    expected=$1 attempts=$2
    while [ "$attempts" -gt 0 ]; do
        reply=$(panel_request '{"action":"tunnel_status"}') || reply='{}'
        actual=$(jsonfilter -s "$reply" -e '@.run.state')
        if [ "$actual" = "$expected" ]; then
            printf '%s\n' "$reply"
            return 0
        fi
        attempts=$((attempts - 1))
        sleep 1
    done
    return 1
}

panel_restored() {
    local family program table_name rules pools
    [ ! -e "$scratch/panel-xray.pid" ] && [ ! -e "$scratch/panel-classifier.pid" ] || return 1
    for family in 4 6; do
        rules=$(ip -n "$gateway" "-$family" rule show pref "$lan_priority") || return 1
        [ -z "$rules" ] || return 1
        rules=$(ip -n "$gateway" "-$family" route show table all) || return 1
        if printf '%s\n' "$rules" | grep -Eq " table $lan_table( |$)"; then return 1; fi
    done
    pools=$(ip netns exec "$gateway" ipset list -n) || return 1
    if printf '%s\n' "$pools" | grep -Fxq -e "$lan_set4" -e "$lan_set6"; then return 1; fi
    for program in iptables ip6tables; do
        for table_name in filter mangle nat; do
            rules=$(firewall "$program" -t "$table_name" -S) || return 1
            case "$rules" in *"$lan_tag"*) return 1 ;; esac
        done
    done
}

panel_trial() {
    local gateway_ns reply family transport tries program pools
    gateway_ns=$(ip netns exec "$gateway" readlink /proc/self/ns/net) || fail panel-namespace
    start "$origin" xray-server "$scratch/xray" run -c "$scratch/server.json"
    start "$gateway" panel-manager "$scratch/manager" lab-serve-tunnel "$scratch" "$token" "$gateway_ns"
    panel_wait stopped 6 >/dev/null || fail panel-socket

    reply=$(panel_request '{"action":"start_tunnel","revision":2}') || fail panel-revision-request
    [ "$(jsonfilter -s "$reply" -e '@.error')" = tunnel-settings-changed ] || fail panel-stale-revision
    pass panel-stale-revision-rejected

    ip -n "$gateway" -4 rule add pref 11900 fwmark 0x2000/0xf000 lookup 190
    panel_request '{"action":"start_tunnel","revision":1}' >/dev/null || fail panel-start-request
    reply=$(panel_wait error 12) || fail panel-conflict-status
    [ "$(jsonfilter -s "$reply" -e '@.run.error')" = stock-vpn-active ] &&
        assert_other_source && assert_direct_and_management || fail panel-conflict-refusal
    ip -n "$gateway" -4 rule del pref 11900 fwmark 0x2000/0xf000 lookup 190
    pass panel-competing-policy-refused

    ip -n "$gateway" -6 rule add pref "$lan_priority" fwmark 0x100/0x100 lookup 191
    panel_request '{"action":"start_tunnel","revision":1}' >/dev/null || fail panel-collision-request
    reply=$(panel_wait error 12) || fail panel-collision-status
    [ "$(jsonfilter -s "$reply" -e '@.run.error')" = tunnel-start-failed ] &&
        [ -n "$(ip -n "$gateway" -6 rule show pref "$lan_priority")" ] || fail panel-owned-route-collision
    ip -n "$gateway" -6 rule del pref "$lan_priority" fwmark 0x100/0x100 lookup 191
    pass panel-owned-route-collision

    panel_request '{"action":"start_tunnel","revision":1}' >/dev/null || fail panel-start-request
    reply=$(panel_wait connected 25) || fail panel-connected-status
    [ "$(jsonfilter -s "$reply" -e '@.run.priority')" -eq 2 ] || fail panel-selected-priority
    assert_protected && assert_direct_and_management || fail panel-traffic
    pass panel-started-and-routed
    for family in 4 6; do
        for transport in tcp udp; do
            [ "$(panel_dns "$family" "$transport" private 53)" = "$protected4 $protected6" ] &&
                [ "$(panel_dns "$family" "$transport" direct 53)" = "$direct4 $direct6" ] || fail panel-dns-routes
            if panel_dns "$family" "$transport" private "$lan_dns_port" >/dev/null; then fail panel-dns-listener-exposed; fi
        done
    done
    ip netns exec "$gateway" ipset test "$lan_set4" "$protected4" >/dev/null 2>&1 &&
        ip netns exec "$gateway" ipset test "$lan_set6" "$protected6" >/dev/null 2>&1 || fail panel-private-dns-ipsets
    pass panel-dns-tcp-udp-ipv4-ipv6
    pass panel-dns-listener-private

    stop "$gateway" panel-xray "$scratch/xray" KILL || fail panel-xray-crash
    panel_wait blocked 5 >/dev/null || fail panel-blocked-status
    blocked "$protected_url4" && blocked "$protected_url6" && assert_direct_and_management || fail panel-crash-guard
    if panel_dns 4 udp private 53 >/dev/null; then fail panel-dns-fallback; fi
    [ "$(panel_dns 6 tcp direct 53)" = "$direct4 $direct6" ] || fail panel-direct-dns-after-crash
    pass panel-dns-fail-closed
    pass panel-protects-after-crash

    panel_request '{"action":"stop_tunnel"}' >/dev/null || fail panel-stop-request
    panel_wait stopped 10 >/dev/null || fail panel-stopped-status
    [ "$(request "$protected_url4")" = "$token $client4" ] &&
        [ "$(request "$protected_url6")" = "$token $client6" ] &&
        assert_direct_and_management || fail panel-restored-direct
    panel_restored || fail panel-resource-residue
    for family in 4 6; do
        [ "$(panel_dns "$family" udp private 53)" = "$direct4 $direct6" ] || fail panel-restored-dns
    done
    pass panel-restored-dns
    pass panel-stopped-and-restored

    panel_request '{"action":"start_tunnel","revision":1}' >/dev/null || fail panel-restart-request
    panel_wait connected 25 >/dev/null || fail panel-restart-status
    stop "$gateway" panel-manager "$scratch/manager" KILL || fail panel-manager-crash
    tries=10
    until panel_restored; do
        tries=$((tries - 1))
        [ "$tries" -gt 0 ] || fail panel-owner-recovery
        sleep 1
    done
    [ "$(request "$protected_url4")" = "$token $client4" ] &&
        [ "$(panel_dns 6 tcp private 53)" = "$direct4 $direct6" ] || fail panel-owner-recovery-path
    pass panel-recovered-after-manager-crash

    cp "$scratch/lan-policy-lease.sh" "$scratch/lease.sh"
    mkdir "$scratch/lease"
    cp "$scratch/plan-destinations" "$scratch/destinations"
    mkfifo "$scratch/lease/hold"
    lease_kind=split
    lease_control watch || fail lan-adapter-watchdog
    wait_lease armed 5 || fail lan-adapter-watchdog-arm
    lease_control prepare || fail lan-adapter-lease-prepare
    start "$gateway" xray-client "$scratch/xray" run -c "$scratch/client-lease.json"
    start "$gateway" classifier "$resolver" --conf-file="$scratch/lease/dnsmasq.conf"
    sleep 1
    cp "$scratch/xray-client.pid" "$scratch/lease/xray.pid"
    cp "$scratch/classifier.pid" "$scratch/lease/classifier.pid"
    (
        lease_control apply || exit 1
        read -r unused < "$scratch/lease/hold"
    ) &
    lease_installer=$!
    wait_lease active 5 || fail lan-adapter-lease-apply
    [ "$(panel_dns 4 udp private 53)" = "$protected4 $protected6" ] &&
        [ "$(request "$protected_url4")" = "$token $protected4" ] &&
        [ "$(request "$protected_url6")" = "$token $client6" ] ||
        fail lan-adapter-lease-routing
    pass lan-adapter-lease-traffic
    kill -KILL "$lease_installer" || fail lan-adapter-installer-disconnect
    wait "$lease_installer" 2>/dev/null || :
    lease_installer=
    wait_lease reverted 30 || fail lan-adapter-deadline
    [ "$(panel_dns 4 udp private 53)" = "$direct4 $direct6" ] &&
        [ "$(request "$protected_url4")" = "$token $client4" ] &&
        [ -z "$(ip -n "$gateway" -4 rule show pref 10)" ] || fail lan-adapter-recovery
    for program in filter mangle nat; do
        case "$(firewall iptables -t "$program" -S)" in *"$lan_tag"*) fail lan-adapter-residue ;; esac
    done
    pools=$(ip netns exec "$gateway" ipset list -n) || fail lan-adapter-ipset
    if printf '%s\n' "$pools" | grep -Fxq "glr_$token"; then fail lan-adapter-ipset-residue; fi
    pass lan-adapter-deadline-reverted
}
