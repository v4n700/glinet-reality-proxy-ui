#!/bin/sh
# The SSH launcher prepends the network snapshot helpers and supplies a tar stream on stdin.

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077
ulimit -c 0
exec 2>/dev/null

fail() {
    printf 'ERROR %s\n' "$1"
    exit 1
}

printf 'GLINET_REALITY_FLINT_PROBE_V1\n'
[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || fail model
[ "$(cat /etc/glversion)" = '4.11.3' ] || fail firmware
[ "$(uname -m)" = 'aarch64' ] || fail architecture
for name in timeout tar sha256sum ip iptables-save ip6tables-save; do
    command -v "$name" >/dev/null || fail "$name"
done
port=$1
count=$2
xray_hash=$3
second_hash=$4
if [ "${5:-}" = manager ]; then
    second=manager
    command -v jsonfilter >/dev/null || fail jsonfilter
    minimum_memory=220000
    minimum_tmp=64000
else
    second=sing-box
    command -v curl >/dev/null || fail curl
    minimum_memory=370000
    minimum_tmp=160000
    hex_port=$(printf '%04X' "$port")
    if awk -v port=":$hex_port" '$2 ~ (port "$") { found=1 } END { exit !found }' /proc/net/tcp /proc/net/tcp6; then
        fail socks-port-in-use
    fi
fi
wan=''
wan_probe=${6:-}
case "$wan_probe" in
    wan-youtube|tv-network) wan=$(wan_main_device) || fail wan-main-route ;;
esac
[ "$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)" -ge "$minimum_memory" ] || fail memory
[ "$(df -k /tmp | awk 'END {print $4}')" -ge "$minimum_tmp" ] || fail tmp-space

baseline=$(network_snapshot) || fail network-snapshot

scratch=$(mktemp -d /tmp/glinet-reality-probe.XXXXXX) || fail temporary-directory
runner=''
running_core=''

stop_core() {
    if [ -r "$scratch/core.pid" ]; then
        pid=$(cat "$scratch/core.pid")
        case "$pid" in
            ''|*[!0-9]*) ;;
            *)
                if [ "$(readlink "/proc/$pid/exe" || :)" = "$scratch/$running_core" ]; then
                    kill "$pid" || :
                fi ;;
        esac
    fi
    if [ -n "$runner" ]; then wait "$runner" || :; fi
    runner=''
    running_core=''
    rm -f "$scratch/core.pid"
}

cleanup() {
    trap '' HUP INT TERM
    stop_core
    for file in xray sing-box manager xray-1.json xray-2.json xray-3.json sing-box-1.json sing-box-2.json sing-box-3.json; do
        rm -f "$scratch/$file"
    done
    rm -f -- "$scratch"/profile-*.uri
    rmdir "$scratch" || :
}

trap cleanup EXIT
trap 'exit 1' HUP INT TERM
timeout -k 2 35 tar -xf - -C "$scratch" || fail transfer
[ "$(sha256sum "$scratch/xray" | cut -d ' ' -f 1)" = "$xray_hash" ] || fail xray-hash
[ "$(sha256sum "$scratch/$second" | cut -d ' ' -f 1)" = "$second_hash" ] || fail "$second-hash"
chmod 700 "$scratch/xray" "$scratch/$second"
xray_ok=0
if (cd "$scratch" && timeout 4 ./xray version >/dev/null); then xray_ok=1; fi
printf 'RUNTIME xray %s\n' "$xray_ok"

probe_manager() {
    [ "$xray_ok" -eq 1 ] || fail xray-runtime
    if [ -n "$wan" ]; then
        set -- --outbound-interface "$wan" --target youtube
    else
        set --
    fi
    candidate=1
    while [ "$candidate" -le "$count" ]; do
        code=0
        result=$(timeout -k 2 17 "$scratch/manager" probe-xray --from-stdin --xray "$scratch/xray" "$@" \
            < "$scratch/profile-$candidate.uri") || code=$?
        state=$(jsonfilter -s "$result" -e '@.state' || :)
        if [ "$code" -eq 0 ] && [ "$state" = xray-https-passed ]; then
            http=$(jsonfilter -s "$result" -e '@.httpsStatus')
            ms=$(jsonfilter -s "$result" -e '@.httpsResponseMs' || :)
            case "$ms" in ''|*[!0-9]*) ms=0 ;; esac
            printf 'RESULT %s xray passed %s %d.%03d\n' "$candidate" "$http" "$((ms / 1000))" "$((ms % 1000))"
            break
        fi
        error=$(jsonfilter -s "$result" -e '@.error' || :)
        case "$error" in
            xray-unavailable) outcome=runtime-unavailable ;;
            invalid-feed|no-supported-profiles) outcome=profile-parameter-unsupported ;;
            xray-config-rejected) outcome=config-rejected ;;
            socks-unavailable|probe-timeout|unexpected-https-response) outcome=$error ;;
            *) outcome=https-probe-failed ;;
        esac
        printf 'RESULT %s xray %s\n' "$candidate" "$outcome"
        candidate=$((candidate + 1))
    done
}

probe_tv_network() {
    [ "$xray_ok" -eq 1 ] || fail xray-runtime
    candidate=0
    while [ "$candidate" -lt "$count" ]; do
        candidate=$((candidate + 1))
        result=$(timeout -k 2 17 "$scratch/manager" probe-xray --from-stdin --xray "$scratch/xray" \
            --outbound-interface "$wan" --target tv-network < "$scratch/profile-$candidate.uri") || continue
        for endpoint in connectivity-http connectivity-https youtube-api youtube-watch video-cdn kick-home; do
            prefix="@.tvNetwork[\"$endpoint\"]"
            status=$(jsonfilter -s "$result" -e "$prefix.httpStatus" || :)
            state=$(jsonfilter -s "$result" -e "$prefix.state" || :)
            playability=$(jsonfilter -s "$result" -e "$prefix.playability" || :)
            case "$status" in [1-5][0-9][0-9]) ;; *) status=0 ;; esac
            case "$state" in response|failed|timeout) ;; *) state=failed ;; esac
            case "$playability" in playable|unavailable|sign-in-required|unknown|bot-check) ;; *) playability=absent ;; esac
            printf 'TV_NETWORK %s %s %s %s %s\n' "$candidate" "$endpoint" "$state" "$status" "$playability"
        done
        watch=$(jsonfilter -s "$result" -e '@.tvNetwork["youtube-watch"].playability' || :)
        portal_http=$(jsonfilter -s "$result" -e '@.tvNetwork["connectivity-http"].httpStatus' || :)
        portal_https=$(jsonfilter -s "$result" -e '@.tvNetwork["connectivity-https"].httpStatus' || :)
        if [ "$watch" = playable ] && [ "$portal_http" = 204 ] && [ "$portal_https" = 204 ]; then break; fi
    done
}

finish_probe() {
    cleanup
    trap - EXIT
    [ ! -e "$scratch" ] || fail cleanup
    after=$(network_snapshot) || fail network-snapshot
    print_network_comparison "$baseline" "$after"
    printf 'GLINET_REALITY_FLINT_PROBE_END\n'
}

if [ "$second" = manager ]; then
    if [ "$wan_probe" = tv-network ]; then probe_tv_network; else probe_manager; fi
    finish_probe
    exit 0
fi

sing_ok=0
if (cd "$scratch" && timeout 4 ./sing-box version >/dev/null); then sing_ok=1; fi
printf 'RUNTIME sing-box %s\n' "$sing_ok"

candidate=1
while [ "$candidate" -le "$count" ]; do
    passed=0
    for core in xray sing-box; do
        if { [ "$core" = xray ] && [ "$xray_ok" -eq 0 ]; } || { [ "$core" = sing-box ] && [ "$sing_ok" -eq 0 ]; }; then
            printf 'RESULT %s %s runtime-unavailable\n' "$candidate" "$core"
            continue
        fi
        config="$scratch/$core-$candidate.json"
        if [ ! -r "$config" ]; then
            printf 'RESULT %s %s profile-parameter-unsupported\n' "$candidate" "$core"
            continue
        fi
        if [ "$core" = xray ]; then
            set -- run -test
        else
            set -- check
        fi
        if ! (cd "$scratch" && "./$core" "$@" -c "$config" >/dev/null); then
            printf 'RESULT %s %s config-rejected\n' "$candidate" "$core"
            continue
        fi

        running_core=$core
        timeout -k 2 15 sh -c 'printf "%s\n" "$$" > "$1/core.pid"; cd "$1"; exec "./$2" run -c "$3"' sh "$scratch" "$core" "$config" >/dev/null &
        runner=$!
        sleep 1
        if ! kill -0 "$runner"; then
            printf 'RESULT %s %s socks-unavailable\n' "$candidate" "$core"
            stop_core
            continue
        fi

        code=0
        result=$(curl --disable --silent --fail --noproxy '' --proxy "socks5h://127.0.0.1:$port" \
            --max-time 8 --output /dev/null --write-out '%{http_code} %{time_starttransfer}' \
            --header 'Accept: application/dns-message' \
            'https://cloudflare-dns.com/dns-query?dns=AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE') || code=$?
        case "$code" in
            0)
                if printf '%s\n' "$result" | awk '$1 ~ /^2[0-9][0-9]$/ && $2 ~ /^[0-9]+\.[0-9]+$/ { valid=1 } END {exit !valid}'; then
                    printf 'RESULT %s %s passed %s\n' "$candidate" "$core" "$result"
                    passed=1
                else
                    printf 'RESULT %s %s unexpected-https-response\n' "$candidate" "$core"
                fi ;;
            28) printf 'RESULT %s %s probe-timeout\n' "$candidate" "$core" ;;
            97) printf 'RESULT %s %s socks-upstream-failed\n' "$candidate" "$core" ;;
            *) printf 'RESULT %s %s https-probe-failed\n' "$candidate" "$core" ;;
        esac
        stop_core
    done
    [ "$passed" -eq 0 ] || break
    candidate=$((candidate + 1))
done
finish_probe
