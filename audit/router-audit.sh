#!/bin/sh
# Run over SSH stdin. The report contains structure and counts, never profile values.

PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL
set -f
exec 2>/dev/null

section() {
    printf '\n[%s]\n' "$1"
}

safe_version() {
    awk 'NR == 1 && length($0) <= 100 && /^[A-Za-z0-9.,_+()\/ -]+$/ { print; exit }'
}

bool_option() {
    value=$(uci -q get "$1")
    case "$value" in
        0|1|true|false) ;;
        '') value=unset ;;
        *) value=other ;;
    esac
    printf '%s=%s\n' "$1" "$value"
}

package_inventory() {
    awk '
        /^(gl-sdk4-(ui-)?|gl-|luci-app-)?(vpn|wireguard|wg-|amnezia|awg|openvpn|ovpn|policy|pbr|firewall|dns|adguard|oui|sing-box|xray|mihomo|nft|iptables|kmod-(tun|wireguard|nft|ipt|nf-flow|mtk|amnezia)|rpcd|ubus|dropbear|nginx|uhttpd)/ &&
        /^[A-Za-z0-9][A-Za-z0-9_.+-]* - [A-Za-z0-9._+~:-]+$/ { print }
    '
}

rule_summary() {
    awk '
        /^[0-9]+:/ {
            priority = $1
            mark = "-"
            table = "-"
            action = "-"
            for (i = 2; i <= NF; i++) {
                if ($i == "fwmark" && $(i+1) ~ /^0x[0-9a-f]+(\/0x[0-9a-f]+)?$/) mark = $(i+1)
                if ($i == "lookup" || $i == "table") {
                    table = $(i+1)
                    if (table !~ /^([0-9]+|local|main|default|unspec)$/) table = "named"
                }
                if ($i ~ /^(blackhole|unreachable|prohibit)$/) action = $i
            }
            print "priority=" priority, "mark=" mark, "table=" table, "action=" action
        }
    '
}

route_summary() {
    awk '
        NF {
            table = "main"
            for (i = 1; i < NF; i++) if ($i == "table") {
                table = $(i+1)
                if (table !~ /^([0-9]+|local|main|default|unspec)$/) table = "named"
                break
            }
            type = ($1 ~ /^(default|local|broadcast|unreachable|blackhole|prohibit|throw)$/) ? $1 : "unicast"
            counts[table " " type]++
        }
        END { for (key in counts) print key, counts[key] }
    ' | sort
}

nft_summary() {
    awk '
        /^[[:space:]]*table[[:space:]]/ {
            tables[$2]++
            if ($2 ~ /^(ip|ip6|inet|arp|bridge|netdev)$/ && $3 ~ /^(fw4|firewall|fw4_pbr|pbr)$/) {
                print "table=" $2 "/" $3
            }
        }
        /hook (prerouting|input|forward|output|postrouting|ingress|egress) priority / {
            for (i = 1; i < NF; i++) if ($i == "hook" && $(i+1) ~ /^(prerouting|input|forward|output|postrouting|ingress|egress)$/) hooks[$(i+1)]++
        }
        /meta mark|ct mark/ { marks++ }
        /flowtable / { flowtables++ }
        END {
            for (family in tables) if (family ~ /^(ip|ip6|inet|arp|bridge|netdev)$/) print "tables_" family "=" tables[family]
            for (hook in hooks) print "hooks_" hook "=" hooks[hook]
            print "mark_rule_lines=" marks+0
            print "flowtables=" flowtables+0
        }
    ' | sort
}

rpc_inventory() {
    for service in vpn-client vpn-server vpn-policy vpn-policy-manager vpn common wg-client ovpn-client awg-client network network.interface; do
        ubus -v list "$service" | awk -v service="$service" '
            /^\047/ { seen=1; next }
            /^[[:space:]]*"[A-Za-z0-9_-]+"[[:space:]]*:/ && seen {
                method=$0
                sub(/^[[:space:]]*"/, "", method)
                sub(/".*/, "", method)
                print service "." method
            }
        '
    done
}

integration_file() {
    path=$1
    name=${path##*/}
    case "$name" in
        *[!A-Za-z0-9_.-]*) return ;;
    esac
    [ -f "$path" ] || return
    printf '%s\n' "$path"
    case "$path" in
        /usr/lib/oui-httpd/*|/usr/share/oui/menu.d/*|/www/views/*)
            if command -v sha256sum >/dev/null; then
                sha256sum "$path" | awk '$1 ~ /^[a-f0-9]+$/ && length($1) == 64 { print "  sha256=" $1 }'
            fi ;;
    esac
}

printf '%s\n' 'GLINET_REALITY_AUDIT_V1'
section system
printf 'kernel=%s\n' "$(uname -r | safe_version)"
printf 'architecture=%s\n' "$(uname -m | safe_version)"
for path in /tmp/sysinfo/board_name /tmp/sysinfo/model /etc/glversion; do
    [ -r "$path" ] || continue
    printf '%s=%s\n' "$path" "$(safe_version < "$path")"
done
if [ -r /etc/openwrt_release ]; then
    awk '/^DISTRIB_(ID|RELEASE|REVISION|TARGET|ARCH)=\047[A-Za-z0-9._\/+-]+\047$/ { print }' /etc/openwrt_release
fi
awk '/^processor[[:space:]]*:/ { n++ } END { print "logical_cpus=" n+0 }' /proc/cpuinfo
awk '/^(MemTotal|MemAvailable|SwapTotal):[[:space:]]+[0-9]+ kB$/ { print $1, $2, $3 }' /proc/meminfo
df -k / /overlay /tmp | awk 'NR > 1 && $2 ~ /^[0-9]+$/ && $4 ~ /^[0-9]+$/ { print "mount=" $NF, "capacity_kib=" $2, "free_kib=" $4 }' | sort -u
if [ -c /dev/net/tun ]; then printf 'tun_device=present\n'; fi
if [ -r /proc/modules ]; then
    awk '$1 ~ /^(tun|nf_tables|nf_conntrack|nf_flow_table|nft_flow_offload|mtk_hnat|shortcut_fe)$/ { print "module=" $1 }' /proc/modules
fi
for name in opkg apk ip nft fw3 fw4 iptables ip6tables ipset dnsmasq ubus uci jsonfilter procd nginx dropbear sha256sum sysupgrade; do
    if command -v "$name" >/dev/null; then printf 'tool=%s\n' "$name"; fi
done

section packages
if command -v opkg >/dev/null; then
    opkg print-architecture | awk '/^arch [A-Za-z0-9_-]+ [0-9]+$/ { print }'
    opkg list-installed | package_inventory
elif command -v apk >/dev/null; then
    apk --print-arch | safe_version
    apk info -v | sed -n 's/^\([A-Za-z0-9_.+-]*\)-\([0-9][A-Za-z0-9._+~:-]*\)$/\1 - \2/p' | package_inventory
fi

section policy_and_services
for name in network firewall dhcp vpnpolicy vpn-policy vpn-client vpn_client wireguard openvpn amneziawg awg_client ovpn_client wg_client pbr mwan3 glconfig; do
    if [ -f "/etc/config/$name" ]; then printf 'uci_present=%s\n' "$name"; fi
done
if command -v uci >/dev/null; then
    bool_option 'firewall.@defaults[0].flow_offloading'
    bool_option 'firewall.@defaults[0].flow_offloading_hw'
    bool_option 'dhcp.@dnsmasq[0].noresolv'
    bool_option 'dhcp.@dnsmasq[0].localuse'
    bool_option 'dhcp.@dnsmasq[0].dnssec'
    bool_option 'network.wan.delegate'
fi
if command -v ubus >/dev/null; then
    ubus list | awk '/^[A-Za-z0-9_.-]+$/ && /^(vpn[._-]|vpn$|network\.interface$|wireguard$|amneziawg$|openvpn$|firewall$|dnsmasq$)/ { print "ubus=" $0 }'
    rpc_inventory
fi
for name in vpn-client vpn-policy vpnpolicy wireguard openvpn amneziawg wg-client ovpn-client pbr mwan3 dnsmasq firewall nginx dropbear; do
    if [ -f "/etc/init.d/$name" ]; then printf 'init_service=%s\n' "$name"; fi
done

section routing
if command -v ip >/dev/null; then
    for family in 4 6; do
        printf 'family=%s\n' "$family"
        ip "-$family" rule show | rule_summary
        ip "-$family" route show table all | route_summary
    done
fi
for value in /proc/sys/net/ipv4/ip_forward /proc/sys/net/ipv6/conf/all/forwarding /proc/sys/net/ipv6/conf/all/disable_ipv6 /proc/sys/net/netfilter/nf_conntrack_count /proc/sys/net/netfilter/nf_conntrack_max; do
    [ -r "$value" ] || continue
    awk -v path="$value" 'NR == 1 && /^[0-9]+$/ { print path "=" $0 }' "$value"
done

section firewall
if command -v nft >/dev/null; then
    nft -nn list ruleset | nft_summary
fi
for family_tool in iptables ip6tables; do
    if command -v "$family_tool" >/dev/null; then
        "$family_tool" -V | awk '/^ip6?tables v[0-9.]+( \([a-z0-9_-]+\))?$/ { print }'
    fi
done
for value in /proc/net/ip_tables_names /proc/net/ip6_tables_names; do
    [ -r "$value" ] || continue
    awk -v path="$value" '/^(filter|nat|mangle|raw|security)$/ { print path "=" $0 }' "$value"
done

section web_integration
for path in /usr/lib/oui-httpd/rpc /usr/lib/oui-httpd/validator /usr/share/oui/menu.d /www/views /usr/share/gl-ngx; do
    if [ -d "$path" ]; then printf 'directory=%s\n' "$path"; fi
done
set +f
for path in /usr/lib/oui-httpd/rpc/*vpn* /usr/lib/oui-httpd/rpc/*wireguard* /usr/lib/oui-httpd/validator/*vpn* /usr/share/oui/menu.d/*vpn* /www/views/*vpn* /www/views/*wireguard*; do
    integration_file "$path"
done
set -f
if [ -r /etc/sysupgrade.conf ]; then
    awk '/^[[:space:]]*[^#[:space:]]/ { n++ } END { print "sysupgrade_entries=" n+0 }' /etc/sysupgrade.conf
fi
printf '%s\n' 'GLINET_REALITY_AUDIT_END'
