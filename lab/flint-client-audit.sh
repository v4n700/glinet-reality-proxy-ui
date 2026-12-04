#!/bin/sh

wan_main_device() {
    local device
    device=$(ubus call network.interface.wan status 2>/dev/null | jsonfilter -e '@.l3_device') || return 1
    case "$device" in ''|*[!a-zA-Z0-9_.-]*) return 1 ;; esac
    ip -4 route show default table main dev "$device" | grep -q '^default ' || return 1
    printf '%s\n' "$device"
}

# Read-only preflight for an already selected LAN client. Emit no IP or MAC.
client_preflight() {
    local client route bridge peer lease neighbour check_ipv6 iptables_rules
    client=$1
    peer=${SSH_CONNECTION%% *}
    if [ "$client" = "$peer" ] || [ -z "$peer" ]; then
        printf 'PREFLIGHT ssh-client verified=false\n'
        return 0
    fi
    printf 'PREFLIGHT ssh-client verified=true\n'
    route=$(ip -4 route get "$client" 2>/dev/null) || route=
    bridge=$(printf '%s\n' "$route" | awk 'NR == 1 && $2 == "dev" {print $3}')
    case "$bridge" in
        ''|*[!a-zA-Z0-9_.-]*)
            printf 'PREFLIGHT lan-bridge verified=false\n'
            return 0 ;;
    esac
    if [ ! -d "/sys/class/net/$bridge/bridge" ]; then
        printf 'PREFLIGHT lan-bridge verified=false\n'
        return 0
    fi
    printf 'PREFLIGHT lan-bridge verified=true\n'
    lease=$(awk -v client="$client" '$3 == client {print tolower($2); exit}' /tmp/dhcp.leases 2>/dev/null) || lease=
    neighbour=$(ip -4 neigh show to "$client" dev "$bridge" | awk '
        $NF !~ /^(FAILED|INCOMPLETE)$/ {
            for (i = 2; i < NF; i++) if ($i == "lladdr") { print tolower($(i+1)); exit }
        }
    ')
    if [ -n "$lease" ] && [ "$lease" = "$neighbour" ]; then
        printf 'PREFLIGHT dhcp-neighbour-match verified=true\n'
    else
        printf 'PREFLIGHT dhcp-neighbour-match verified=false\n'
    fi
    if [ -n "$neighbour" ]; then
        check_ipv6=$(ip -6 neigh show dev "$bridge" | awk -v mac="$neighbour" '
            $NF !~ /^(FAILED|INCOMPLETE)$/ && $1 !~ /^fe80:/ {
                for (i = 2; i < NF; i++) if ($i == "lladdr" && tolower($(i+1)) == mac) found = 1
            }
            END {print found ? "present" : "not-observed"}
        ')
        printf 'PREFLIGHT client-global-ipv6 %s\n' "$check_ipv6"
    fi
    if wan_main_device >/dev/null; then
        printf 'PREFLIGHT wan-main-route verified=true\n'
    else
        printf 'PREFLIGHT wan-main-route verified=false\n'
    fi
    iptables_rules=$(iptables-save) || return 0
    if printf '%s\n' "$iptables_rules" | grep -Eq ' -j FLOWOFFLOAD( |$)'; then
        printf 'PREFLIGHT flowoffload present\n'
    else
        printf 'PREFLIGHT flowoffload not-observed\n'
    fi
}
