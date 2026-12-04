#!/bin/sh
set -eu

case "$0" in
    */*) script_dir=${0%/*} ;;
    *) script_dir=. ;;
esac

output=$(
    opkg() {
        case "$1" in
            print-architecture) printf 'arch aarch64_cortex-a53 10\n' ;;
            list-installed) printf 'gl-sdk4-ui-vpndashboard - 4.11.3-1\n' ;;
        esac
    }
    uci() {
        case "$3" in
            *flow_offloading_hw) printf '1\n' ;;
            *) printf 'SYNTHETIC_SECRET_FROM_UCI\n' ;;
        esac
    }
    ip() {
        case "$2" in
            rule) printf '725: from 192.0.2.93 fwmark 0x800/0x800 lookup 555\n' ;;
            route) printf '2001:db8:abcd::/64 dev SYNTHETIC_INTERFACE table 555\n' ;;
        esac
    }
    ubus() {
        case "$*" in
            list) printf 'vpn-client\n' ;;
            '-v list vpn-client') printf '\047vpn-client\047 @01234567\n\t"get_state":{"selector":"SYNTHETIC_RPC_VALUE"}\n' ;;
        esac
    }
    nft() {
        printf '%s\n' \
            'table inet fw4 {' \
            '  type filter hook prerouting priority mangle; policy accept;' \
            '  ip daddr 198.51.100.27 meta mark set 0x800 comment "SYNTHETIC_FIREWALL_COMMENT"' \
            '}' \
            'table ip SYNTHETIC_TABLE {}'
    }
    . "$script_dir/router-audit.sh"
)

case "$output" in
    *SYNTHETIC_*|*192.0.2.93*|*2001:db8:abcd*|*198.51.100.27*)
        printf >&2 'Audit emitted a sensitive fixture value.\n'
        exit 1 ;;
esac

for line in 'GLINET_REALITY_AUDIT_END' 'gl-sdk4-ui-vpndashboard - 4.11.3-1' \
    'firewall.@defaults[0].flow_offloading_hw=1' 'vpn-client.get_state' \
    'priority=725: mark=0x800/0x800 table=555 action=-' '555 unicast 1' \
    'table=inet/fw4' 'hooks_prerouting=1' 'mark_rule_lines=1'; do
    if ! printf '%s\n' "$output" | grep -Fxq -- "$line"; then
        printf >&2 'Audit omitted fixture metadata: %s\n' "$line"
        exit 1
    fi
done

printf 'Audit fixture metadata and redaction passed.\n'
