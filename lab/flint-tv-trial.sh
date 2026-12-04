#!/bin/sh

# Launched on the supported Flint 2 after the policy fixture has passed.
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
ulimit -c 0
exec 2>/dev/null

fail() { printf 'ERROR %s\n' "$1"; exit 1; }
printf 'FLINT_TV_TRIAL_V1\n'
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || fail model
[ "$(cat /etc/glversion)" = 4.11.3 ] || fail firmware
[ "$(uname -m)" = aarch64 ] || fail architecture
for command in ip iptables ip6tables iptables-save ip6tables-save conntrack flock timeout tar sha256sum ubus jsonfilter ping; do
    command -v "$command" >/dev/null || fail "command-$command"
done
iptables -V | grep -q '(legacy)' && ip6tables -V | grep -q '(legacy)' || fail legacy-firewall
check_policy_environment() {
    local early_rules
    [ -d /sys/module/xt_TPROXY ] || fail tproxy-kernel-module
    [ "$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6)" = 1 ] || fail ipv6-active
    if ip -6 route show default table all | grep -q '^default '; then fail ipv6-default; fi
    if iptables-save | grep -Eq ' -j FLOWOFFLOAD( |$)'; then fail offload-active; fi
    early_rules=$(ip -4 rule show | awk '$1 + 0 > 0 && $1 + 0 < 10 {$1=$1; print}')
    if [ -n "$early_rules" ]; then
        printf '%s\n' "$early_rules" | awk '
            $1 != "1:" || $2 != "from" || $3 != "all" { exit 1 }
            NF == 5 && $4 == "lookup" && $5 == "16800" { next }
            NF == 7 && $4 == "iif" && $6 == "lookup" && $7 == "16800" { next }
            { exit 1 }
        ' || fail early-route-rule
        [ -z "$(ip -4 route show table 16800 2>/dev/null)" ] || fail early-route-table
    fi
}
check_policy_environment
printf 'STEP firmware-and-routes\n'

client=$1 xray_hash=$2 manager_hash=$3 helper_hash=$4 tag=$5 proxy_port=$6 dns_port=$7
quic_probe_port=$8
stats_port=$9
transport_mode=${10}
profile_check=${11}
dns_preference=${12}
trial_mode=${13}
route_scope=${14}
preferred_profile=${15:-0}
diagnostic_scope=${16:-standard}
case "$transport_mode" in tcp|quic) ;; *) fail transport-mode ;; esac
case "$profile_check" in revalidate|standard) ;; *) fail profile-check-mode ;; esac
case "$dns_preference" in auto|doh) ;; *) fail dns-mode ;; esac
case "$trial_mode" in standard|without-amnezia) ;; *) fail trial-mode ;; esac
case "$route_scope" in television|split) ;; *) fail trial-scope ;; esac
case "$diagnostic_scope:$route_scope" in standard:*|media:split|lan-policy:split) ;; *) fail diagnostic-scope ;; esac
peer=${SSH_CONNECTION%% *}
[ -n "$peer" ] || fail management-client
if [ "$route_scope" = split ]; then
    [ "$trial_mode:$transport_mode:$dns_preference" = without-amnezia:quic:doh ] || fail split-mode
    client=$peer
else
    [ "$client" != "$peer" ] || fail management-client
fi
route=$(ip -4 route get "$client") || fail client-route
bridge=$(printf '%s\n' "$route" | awk 'NR == 1 && $2 == "dev" {print $3}')
case "$bridge" in ''|*[!a-zA-Z0-9_.-]*) fail client-bridge ;; esac
[ -d "/sys/class/net/$bridge/bridge" ] || fail client-bridge
client_neighbour() {
    ip -4 neigh show to "$client" dev "$bridge" | awk '
        $NF !~ /^(FAILED|INCOMPLETE)$/ {
            for (i = 2; i < NF; i++) if ($i == "lladdr") { print tolower($(i+1)); exit }
        }
    '
}
lan=$(ip -4 route show table main dev "$bridge" scope link | awk '
    $1 ~ /^[0-9.]+\/[0-9]+$/ {count++; cidr=$1}
    END {if (count == 1) print cidr}
')
[ -n "$lan" ] || fail lan-subnet
wan=$(wan_main_device) || fail wan-main-route
if [ "$route_scope" = split ]; then
    for command in dnsmasq ipset; do command -v "$command" >/dev/null || fail "command-$command"; done
    check_split_lan() {
        local state connected device
        state=$(ubus -t 4 call network.interface.lan status) || fail stock-lan
        [ "$(jsonfilter -s "$state" -e '@.l3_device')" = "$bridge" ] || fail stock-lan
        gateway=$(jsonfilter -s "$state" -e '@["ipv4-address"][0].address') || fail stock-lan
        case "$gateway" in ''|*[!0-9.]*) fail stock-lan ;; esac
        connected=$(ip -4 route show table main scope link | awk '{for (i=1; i<NF; i++) if ($i=="dev") print $(i+1)}')
        for device in $connected; do
            case "$device" in "$bridge"|"$wan") continue ;; esac
            [ ! -d "/sys/class/net/$device/bridge" ] || fail additional-lan-bridge
        done
    }
    check_split_lan
    [ -x /usr/sbin/dnsmasq ] || fail dnsmasq-binary
    classifier_port=$((stats_port + 1))
    printf 'STEP primary-lan-and-wan\n'
else
    lease_mac=$(awk -v client="$client" '$3 == client {print tolower($2); exit}' /tmp/dhcp.leases)
    [ -n "$lease_mac" ] || fail client-dhcp
    neighbour_mac=$(client_neighbour)
    if [ "$lease_mac" != "$neighbour_mac" ]; then
        ping -c 1 -W 2 "$client" >/dev/null || :
        neighbour_mac=$(client_neighbour)
    fi
    [ "$lease_mac" = "$neighbour_mac" ] || fail client-neighbour
    printf 'STEP television-and-wan\n'
fi
ephemeral_low=$(awk 'NR == 1 {print $1; exit}' /proc/sys/net/ipv4/ip_local_port_range) || fail ephemeral-range
ephemeral_high=$(awk 'NR == 1 {print $2; exit}' /proc/sys/net/ipv4/ip_local_port_range) || fail ephemeral-range
printf '%s %s\n' "$ephemeral_low" "$ephemeral_high" | grep -Eq '^[0-9]+ [0-9]+$' || fail ephemeral-range
for port in "$proxy_port" "$dns_port" "$quic_probe_port" "$stats_port" ${classifier_port:+"$classifier_port"}; do
    if [ "$port" -ge "$ephemeral_low" ] && [ "$port" -le "$ephemeral_high" ]; then fail ephemeral-port; fi
    hex_port=$(printf '%04X' "$port") || fail test-port
    if awk -v port=":$hex_port" '$2 ~ (port "$") { found=1 } END { exit !found }' \
        /proc/net/tcp /proc/net/tcp6 /proc/net/udp /proc/net/udp6; then
        fail port-busy
    fi
done
printf 'STEP test-ports\n'
[ "$(df -k /tmp | awk 'END {print $4}')" -ge 84000 ] || fail tmp-space
baseline=
if [ "$trial_mode" = standard ]; then baseline=$(network_snapshot) || fail network-snapshot; fi
scratch=$(mktemp -d /tmp/glinet-reality-policy.XXXXXX) || fail workspace
mkdir "$scratch/lease" || fail lease-directory
printf '%s\n' "$$" > "$scratch/lease/controller.pid" || fail lease-pid-file
if [ "$diagnostic_scope" = media ]; then printf '%s %s\n' "$peer" "$wan" > "$scratch/lease/media-peer" || fail media-peer; fi
if [ "$transport_mode" = tcp ]; then : > "$scratch/lease/tcp-only"; fi
lifetime=120
runtime_pid=
diagnostic_job=
diagnostic_doh_job=
runtime_doh_pid=
classifier_pid=
trace_pid=

stop_trial_process() {
    local pidfile executable pid
    pidfile=$1 executable=$2
    if [ -r "$pidfile" ]; then
        pid=$(cat "$pidfile")
        case "$pid" in
            ''|*[!0-9]*) return 1 ;;
        esac
        if [ "$(readlink "/proc/$pid/exe" 2>/dev/null || :)" = "$scratch/$executable" ]; then
            kill -TERM "$pid" || :
        fi
    fi
}

stop_diagnostic() {
    stop_trial_process "$scratch/diagnostic-doh.pid" helper || return 1
    stop_trial_process "$scratch/diagnostic.pid" xray || return 1
    if [ -n "$diagnostic_doh_job" ]; then wait "$diagnostic_doh_job" || :; fi
    if [ -n "$diagnostic_job" ]; then wait "$diagnostic_job" || :; fi
    rm -f -- "$scratch/diagnostic.pid" "$scratch/diagnostic-doh.pid"
    diagnostic_job=
    diagnostic_doh_job=
}

lease_control() {
    action=$1
    if [ "$route_scope" = split ]; then
        set -- "$scratch/lease" "$bridge" "$lan" "$gateway" "$proxy_port" "$classifier_port" "$tag" "$lifetime" /usr/sbin/dnsmasq
    else
        set -- "$scratch/lease" "$bridge" "$client" "$lease_mac" "$lan" "$proxy_port" "$dns_port" "$tag" "$lifetime"
    fi
    if [ "$action" = watch ]; then
        "$scratch/helper" watch-lease "$@"
    else
        sh "$scratch/lease.sh" "$action" "$@"
    fi
}

cleanup() {
    result=$?
    trap - EXIT
    trap '' HUP INT TERM
    if [ -n "$trace_pid" ]; then
        if [ "$(readlink "/proc/$trace_pid/exe" 2>/dev/null || :)" = "$scratch/helper" ]; then
            kill -TERM "$trace_pid" || :
        fi
        wait "$trace_pid" || :
    fi
    stop_diagnostic || fail diagnostic-cleanup
    if [ -f "$scratch/lease/state" ] && [ "$(cat "$scratch/lease/state")" != reverted ]; then
        attempts=5
        until lease_control revert; do
            attempts=$((attempts - 1))
            [ "$attempts" -gt 0 ] || fail rollback-pending
            sleep 1
        done
    fi
    if [ -n "$runtime_doh_pid" ]; then wait "$runtime_doh_pid" || :; fi
    if [ -n "$classifier_pid" ]; then wait "$classifier_pid" || :; fi
    if [ -n "$runtime_pid" ]; then wait "$runtime_pid" || :; fi
    sleep 1
    case "$scratch" in
        /tmp/glinet-reality-policy.??????) rm -rf -- "$scratch" || fail cleanup ;;
        *) fail cleanup ;;
    esac
    if [ -n "$baseline" ]; then
        after=$(network_snapshot) || fail network-snapshot
        print_network_comparison "$baseline" "$after"
        [ "$baseline" = "$after" ] || fail network-changed
    fi
    printf 'FLINT_TV_TRIAL_END\n'
    exit "$result"
}

trap cleanup EXIT
trap 'exit 1' HUP INT TERM
printf 'STEP upload\n'
timeout -k 2 35 tar -xf - -C "$scratch" || fail transfer
for program in xray manager helper; do
    case "$program" in xray) expected=$xray_hash ;; manager) expected=$manager_hash ;; helper) expected=$helper_hash ;; esac
    [ "$(sha256sum "$scratch/$program" | awk '{print $1}')" = "$expected" ] || fail "$program-hash"
    chmod 0700 "$scratch/$program"
done

if [ "$route_scope" = split ]; then
    split_set=glr_$tag
    stock_set=$(stock_destination_list set) || fail stock-destination-set
    stock_destination_list | "$scratch/helper" compile-split-list - > "$scratch/destinations" || fail stock-destination-list
    awk '
        { count[$1]++ }
        END { printf "STOCK_LIST %d %d %d\n", count["domain"], count["ipv4"], count["ipv6"] }
    ' "$scratch/destinations"
    ipset save "$stock_set" > "$scratch/stock-set" || fail stock-ipset-snapshot
    awk -v source="$stock_set" -v target="$split_set" '
        $1 == "create" && $2 == source && $3 == "hash:net" && $4 == "family" && $5 == "inet" { valid=1; next }
        valid && $1 == "add" && $2 == source && $3 ~ /^[0-9.]+(\/[0-9]+)?$/ { print "add", target, $3; next }
        { exit 1 }
        END { if (!valid) exit 1 }
    ' "$scratch/stock-set" > "$scratch/split-set" || fail stock-ipset-format
    rm -f -- "$scratch/stock-set"
    classifier_config=$scratch/classifier.conf
    if [ "$diagnostic_scope" = lan-policy ]; then
        classifier_config=$scratch/lease/dnsmasq.conf
    else
    cat > "$classifier_config" <<EOF
keep-in-foreground
user=root
no-resolv
no-hosts
no-poll
bind-interfaces
cache-size=0
listen-address=$gateway,127.0.0.1
port=$classifier_port
pid-file=$scratch/classifier.pid
log-facility=-
server=$gateway#53
EOF
    while read -r kind destination; do
        case "$kind" in
            domain)
                printf 'ipset=/%s/%s\nserver=/%s/127.0.0.1#%s\n' \
                    "$destination" "$split_set" "$destination" "$dns_port" >> "$scratch/classifier.conf" ;;
            ipv4) printf 'add %s %s\n' "$split_set" "$destination" >> "$scratch/split-set" ;;
            ipv6) : ;; # The firmware's IPv6 forwarding is disabled in this trial.
            *) fail stock-destination-type ;;
        esac
    done < "$scratch/destinations"
    /usr/sbin/dnsmasq --test --conf-file="$classifier_config" || fail classifier-config
    fi
fi

amnezia_state() {
    local interfaces device link flags
    interfaces=$(awg show interfaces) || return 1
    for device in $interfaces; do
        case "$device" in *[!a-zA-Z0-9_.-]*) return 1 ;; esac
        link=$(ip -o link show dev "$device") || return 1
        flags=${link#*<}
        [ "$flags" != "$link" ] || return 1
        case ",${flags%%>*}," in
            *,UP,*) printf '%s\n' active; return 0 ;;
        esac
    done
    printf '%s\n' inactive
}

require_amnezia_inactive() {
    if [ "$trial_mode" != without-amnezia ]; then return 0; fi
    local state
    state=$(amnezia_state) || fail amnezia-state
    [ "$state" = inactive ] || fail amnezia-active
}

profile_http_status() {
    local code
    code=$(jsonfilter -s "$profile_result" -e "@.tvNetwork[\"$1\"].httpStatus" || :)
    case "$code" in [1-5][0-9][0-9]) printf '%s\n' "$code" ;; *) printf '0\n' ;; esac
}

check_split_profile() {
    local number phase http https watch cdn
    number=$1 phase=$2
    profile_result=$(timeout -k 2 17 "$scratch/manager" probe-xray --from-stdin --xray "$scratch/xray" \
        --outbound-interface "$wan" --target tv-network < "$scratch/profile-$number.uri") || profile_result='{}'
    http=$(profile_http_status connectivity-http)
    https=$(profile_http_status connectivity-https)
    watch=$(profile_http_status youtube-watch)
    cdn=$(profile_http_status video-cdn)
    playability=$(jsonfilter -s "$profile_result" -e '@.tvNetwork["youtube-watch"].playability' || :)
    case "$playability" in playable|unavailable|sign-in-required|bot-check) ;; *) playability=unknown ;; esac
    printf 'PROFILE %s %s %s %s %s %s %s\n' "$phase" "$number" "$http" "$https" "$watch" "$cdn" "$playability"
    [ "$http:$https:$watch" = 204:204:200 ] && [ "$cdn" -ge 200 ] && [ "$cdn" -lt 500 ]
}

choose_split_profile() {
    local number fallback best seen ready_count
    fallback= best= seen=' ' ready_count=0
    for number in "$preferred_profile" 5 3 4 6 7 8 1 2; do
        [ -s "$scratch/profile-$number.uri" ] || continue
        case "$seen" in *" $number "*) continue ;; esac
        seen="$seen$number "
        if check_split_profile "$number" before-switch; then
            ready_profiles="$ready_profiles $number"
            ready_count=$((ready_count + 1))
            if [ "$playability" = playable ] && [ -z "$best" ]; then best=$number; fi
            if [ -z "$fallback" ]; then fallback=$number; fi
            if [ -n "$best" ] && [ "$ready_count" -ge 2 ]; then break; fi
        fi
    done
    working_profile=${best:-$fallback}
    [ -n "$working_profile" ]
}

working_profile= ready_profiles=
if [ "$trial_mode" = without-amnezia ]; then
    command -v awg >/dev/null || fail command-awg
    [ "$(amnezia_state)" = active ] || fail amnezia-active-baseline
    if [ "$route_scope" = split ]; then
        printf 'STEP find-wan-profile\n'
        choose_split_profile || fail wan-profile-before-switch
        [ "$(amnezia_state)" = active ] || fail amnezia-active-baseline
    fi
    printf 'AMNEZIA awaiting-off\n'
    previous=
    attempts=50
    while [ "$attempts" -gt 0 ]; do
        state=$(amnezia_state) || state=unknown
        if [ "$state" = inactive ]; then
            current=$(network_snapshot) || fail network-snapshot
            if [ "$current" = "$previous" ]; then
                baseline=$current
                break
            fi
            previous=$current
        else
            previous=
        fi
        attempts=$((attempts - 1))
        sleep 2
    done
    [ -n "$baseline" ] || fail amnezia-off-timeout
    check_policy_environment
    [ "$(wan_main_device)" = "$wan" ] || fail wan-interface-changed
    if [ "$route_scope" = split ]; then check_split_lan
    else [ "$(client_neighbour)" = "$lease_mac" ] || fail client-neighbour; fi
    require_amnezia_inactive
    printf 'AMNEZIA inactive\n'
fi

printf 'STEP wan-probe\n'
if [ "$route_scope" = split ]; then
    if ! check_split_profile "$working_profile" after-switch; then
        preferred=$working_profile
        working_profile=
        tried=0
        for number in $ready_profiles; do
            [ "$number" != "$preferred" ] || continue
            tried=$((tried + 1))
            [ "$tried" -le 3 ] || break
            if check_split_profile "$number" after-switch; then working_profile=$number; break; fi
        done
        [ -n "$working_profile" ] || fail wan-profile-after-switch
    fi
    printf 'PROFILE_SELECTED %s\n' "$working_profile"
    printf 'KICK_STATUS %s\n' "$(profile_http_status kick-home)"
elif [ "$profile_check" = revalidate ]; then
    result=$(timeout -k 2 17 "$scratch/manager" probe-xray --from-stdin --xray "$scratch/xray" \
        --outbound-interface "$wan" --target tv-network < "$scratch/profile-1.uri") || fail profile-revalidation
    [ "$(jsonfilter -s "$result" -e '@.tvNetwork["connectivity-http"].httpStatus')" = 204 ] &&
        [ "$(jsonfilter -s "$result" -e '@.tvNetwork["connectivity-https"].httpStatus')" = 204 ] &&
        [ "$(jsonfilter -s "$result" -e '@.tvNetwork["youtube-watch"].playability')" = playable ] ||
        fail profile-revalidation
    kick_status=$(jsonfilter -s "$result" -e '@.tvNetwork["kick-home"].httpStatus' || :)
    case "$kick_status" in [1-5][0-9][0-9]) ;; *) kick_status=0 ;; esac
    printf 'KICK_STATUS %s\n' "$kick_status"
    working_profile=1
    printf 'EVENT profile-revalidated\n'
else
    for number in 3 1 2; do
        file="$scratch/profile-$number.uri"
        [ -s "$file" ] || continue
        if timeout -k 2 17 "$scratch/manager" probe-xray --from-stdin --xray "$scratch/xray" \
            --outbound-interface "$wan" --target youtube < "$file" | grep -q '"state":"xray-https-passed"'; then
            working_profile=$number
            break
        fi
    done
fi
[ -n "$working_profile" ] || fail wan-youtube-probe
rm -f -- "$scratch"/profile-*.uri

probe_dns() {
    local mode udp_job tcp_ok udp_ok
    mode=$1
    tcp_ok=failed udp_ok=failed
    "$scratch/helper" check-tv dns-udp "$dns_port" &
    udp_job=$!
    if "$scratch/helper" check-tv dns-tcp "$dns_port"; then tcp_ok=passed; fi
    if wait "$udp_job"; then udp_ok=passed; fi
    printf 'PROBE %s dns-tcp %s\nPROBE %s dns-udp %s\n' "$mode" "$tcp_ok" "$mode" "$udp_ok"
    [ "$tcp_ok" = passed ] && [ "$udp_ok" = passed ]
}

start_doh() {
    sh -c 'printf "%s\n" "$$" > "$1"; shift; exec "$@"' sh \
        "$1" "$scratch/helper" serve-tv-doh "$2" "$dns_port" "$quic_probe_port" "$3" > "$scratch/doh-ready" &
    doh_job=$!
    sleep 1
    kill -0 "$doh_job" && grep -q '^DOH_READY$' "$scratch/doh-ready"
}

select_dns() {
    local mode
    mode=$1
    sed "s/\"interface\":\"flint-wan-placeholder\"/\"interface\":\"$wan\"/" \
        "$scratch/client-$working_profile-$mode.json" > "$scratch/active.json" || return 1
    sed 's/"listen":"0.0.0.0"/"listen":"127.0.0.1"/g' "$scratch/active.json" > "$scratch/diagnostic.json" || return 1
    timeout -k 2 8 "$scratch/xray" run -test -c "$scratch/diagnostic.json" >/dev/null || return 1
    timeout -k 2 22 sh -c 'printf "%s\n" "$$" > "$1/diagnostic.pid"; exec "$1/xray" run -c "$1/diagnostic.json"' \
        sh "$scratch" >/dev/null &
    diagnostic_job=$!
    sleep 1
    if [ "$mode" = doh ]; then
        start_doh "$scratch/diagnostic-doh.pid" 127.0.0.1 22 || return 3
        diagnostic_doh_job=$doh_job
    fi
    if ! kill -0 "$diagnostic_job" || ! probe_dns "$mode"; then
        stop_diagnostic || return 3
        return 1
    fi
    if [ "$transport_mode" = quic ]; then
        if "$scratch/helper" check-tv http3 "$quic_probe_port"; then
            printf 'PROBE %s http3 passed\n' "$mode"
        else
            printf 'PROBE %s http3 failed\n' "$mode"
            stop_diagnostic || return 3
            return 2
        fi
    fi
    stop_diagnostic || return 3
}

printf 'STEP dns-and-http3\n'
dns_mode=raw
if [ "$dns_preference" = doh ]; then dns_mode=doh; fi
diagnostic_exit=0
select_dns "$dns_mode" || diagnostic_exit=$?
if [ "$dns_mode" = raw ] && [ "$diagnostic_exit" -eq 1 ]; then
    dns_mode=doh
    diagnostic_exit=0
    select_dns "$dns_mode" || diagnostic_exit=$?
fi
[ "$diagnostic_exit" -ne 3 ] || fail diagnostic-cleanup
if [ "$diagnostic_exit" -eq 2 ] && [ "$profile_check" = revalidate ] && [ "$route_scope" = television ]; then
    : > "$scratch/lease/tcp-only" || fail transport-mode
    printf 'MODE tcp\n'
    diagnostic_exit=0
fi
[ "$diagnostic_exit" -ne 2 ] || fail http3-over-reality
[ "$diagnostic_exit" -eq 0 ] || fail dns-over-reality
printf 'MODE_DNS %s\n' "$dns_mode"
timeout -k 2 8 "$scratch/xray" run -test -c "$scratch/active.json" >/dev/null || fail xray-config
require_amnezia_inactive
printf 'STEP watchdog\n'
lease_control watch || fail watchdog
attempts=5
until [ -r "$scratch/lease/state" ] && [ "$(cat "$scratch/lease/state")" = armed ]; do
    attempts=$((attempts - 1))
    [ "$attempts" -gt 0 ] || fail watchdog-arm
    sleep 1
done
lease_control prepare || fail policy-prepare
timeout -k 2 "$lifetime" sh -c 'printf "%s\n" "$$" > "$1/lease/xray.pid"; exec "$1/xray" run -c "$1/active.json"' \
    sh "$scratch" >/dev/null &
runtime_pid=$!
sleep 1
kill -0 "$runtime_pid" || fail xray-start
[ -r "$scratch/lease/xray.pid" ] || fail xray-pid
active_pid=$(cat "$scratch/lease/xray.pid")
case "$active_pid" in ''|*[!0-9]*) fail xray-pid ;; esac
[ "$(readlink "/proc/$active_pid/exe")" = "$scratch/xray" ] || fail xray-start
[ "$(wan_main_device)" = "$wan" ] || fail wan-interface-changed
if [ "$dns_mode" = doh ]; then
    doh_bind=0.0.0.0
    if [ "$route_scope" = split ]; then doh_bind=127.0.0.1; fi
    start_doh "$scratch/lease/doh.pid" "$doh_bind" "$lifetime" || fail xray-doh-listener
    runtime_doh_pid=$doh_job
fi
if [ "$route_scope" = split ]; then
    ipset -exist restore < "$scratch/split-set" || fail split-ipset-restore
    sh -c 'printf "%s\n" "$$" > "$1/lease/classifier.pid"; exec /usr/sbin/dnsmasq --conf-file="$2"' \
        sh "$scratch" "$classifier_config" >/dev/null &
    classifier_pid=$!
    sleep 1
    kill -0 "$classifier_pid" || fail classifier-start
    "$scratch/helper" check-tv dns-udp "$classifier_port" || fail classifier-dns-udp
    "$scratch/helper" check-tv dns-tcp "$classifier_port" || fail classifier-dns-tcp
    printf 'STEP classified-dns-verified\n'
fi

query_stats() {
    "$scratch/xray" api statsquery --server="127.0.0.1:$stats_port" -t 2 -pattern '>>>traffic>>>'
}

report_stats() {
    local data name value device media_up media_down
    data=$(query_stats) || return 0
    device=0 media_up=0 media_down=0
    for name in 'inbound>>>tv-device>>>traffic>>>downlink' 'outbound>>>tv-media>>>traffic>>>uplink' 'outbound>>>tv-media>>>traffic>>>downlink'; do
        value=$(printf '%s\n' "$data" | jsonfilter -e "@.stat[@.name=\"$name\"].value") || value=0
        case "$value" in ''|*[!0-9]*) value=0 ;; esac
        case "$name" in
            inbound*) device=$value ;;
            *uplink) media_up=$value ;;
            *downlink) media_down=$value ;;
        esac
    done
    printf 'XRAY_BYTES %s %s %s\n' "$device" "$media_up" "$media_down"
}

query_stats >/dev/null || fail stats-api
"$scratch/helper" trace-tv "$bridge" "$client" > "$scratch/lan-counters" &
trace_pid=$!
sleep 1
kill -0 "$trace_pid" && grep -q '^WIRE ' "$scratch/lan-counters" || fail lan-counters
require_amnezia_inactive
lease_control apply || fail policy-apply
rule_tag=glinet-reality-tv-$tag
if [ "$route_scope" = split ]; then rule_tag=glinet-reality-split-$tag
else conntrack -D -f ipv4 --orig-src "$client" >/dev/null 2>&1 || :; fi
remaining=$lifetime
if [ "$diagnostic_scope" = lan-policy ]; then
    read -r uptime _ < /proc/uptime
    remaining=$(( $(cat "$scratch/lease/deadline") - ${uptime%%.*} ))
    [ "$remaining" -gt 0 ] || fail lease-expired
fi
printf 'READY %d\n' "$remaining"

while [ "$(cat "$scratch/lease/state")" != reverted ]; do
    require_amnezia_inactive
    if ! kill -0 "$runtime_pid" 2>/dev/null; then
        if [ "$(cat "$scratch/lease/state")" = active ]; then printf 'EVENT xray-stopped\n'; fi
    fi
    if [ "$diagnostic_scope" = lan-policy ]; then
        traffic=$(iptables -w 2 -t mangle -nvx -L "gr_$tag" | awk '
            $3 == "TPROXY" {packets += $1; bytes += $2; protocol[$4] += $1}
            END {printf "%d %d %d %d", packets, bytes, protocol["tcp"], protocol["udp"]}
        ')
        dns_traffic=$(for suffix in t u; do iptables -w 2 -t nat -nvx -L "gr_$tag$suffix"; done | awk '
            $3 == "DNAT" {protocol[$4] += $1}
            END {printf "%d %d", protocol["tcp"], protocol["udp"]}
        ')
    else
    traffic=$(iptables -w 2 -t mangle -nvx -L PREROUTING | awk -v tag="$rule_tag" '
        $3 == "TPROXY" && index($0, tag) {packets += $1; bytes += $2; protocol[$4] += $1}
        END {printf "%d %d %d %d", packets, bytes, protocol["tcp"], protocol["udp"]}
    ')
    dns_traffic=$(iptables -w 2 -t nat -nvx -L PREROUTING | awk -v tag="$rule_tag" '
        $3 == "REDIRECT" && index($0, tag) {protocol[$4] += $1}
        END {printf "%d %d", protocol["tcp"], protocol["udp"]}
    ')
    fi
    printf 'TRAFFIC %s %s\n' "$traffic" "$dns_traffic"
    report_stats
    tail -n 1 "$scratch/lan-counters"
    if [ "$dns_mode" = doh ]; then tail -n 1 "$scratch/doh-ready"; fi
    sleep 3
done
if [ "$diagnostic_scope" = media ] && [ -f "$scratch/lease/media-snapshot" ]; then cat "$scratch/lease/media-snapshot"; fi
printf 'EVENT rollback-verified\n'
