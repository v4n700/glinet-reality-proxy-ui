#!/bin/sh
# Inspect package ownership and the live policy shape without retrieving profiles.

PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL
set -f
exec 2>/dev/null

printf '%s\n' 'GLINET_REALITY_DASHBOARD_V1' '[package_files]'
for pkg in gl-sdk4-vpn-client gl-sdk4-vpn-policy gl-sdk4-ui-vpndashboard gl-sdk4-ui-vpn-client gl-sdk4-wg-client gl-sdk4-ovpn-client gl-sdk4-firewall gl-sdk4-dns gl-oui-rpc; do
    printf 'package=%s\n' "$pkg"
    opkg files "$pkg" | awk '
        /^\/(etc\/(config|init.d|hotplug.d)|lib\/netifd|usr\/(bin|sbin|lib|share)|www\/views)\/[A-Za-z0-9+_.\/-]+$/ { print }
    '
done

printf '\n%s\n' '[dashboard_tokens]'
for path in /usr/lib/oui-httpd/rpc/vpn-client /www/views/gl-sdk4-ui-vpndashboard.common.js.gz /www/views/gl-sdk4-ui-vpn-client.common.js.gz; do
    [ -r "$path" ] || continue
    printf 'component=%s\n' "$path"
    case "$path" in
        *.gz) gzip -dc "$path" ;;
        *) cat "$path" ;;
    esac | tr -cs 'A-Za-z0-9_-' '\n' | awk '
        {
            name=tolower($0)
            if (length(name) > 48 || $0 !~ /^[A-Za-z_][A-Za-z0-9_-]+$/) next
            if (name ~ /^(add|apply|check|clear|create|del|delete|enable|get|list|load|modify|remove|set|start|stop|switch|update)_/ &&
                name ~ /vpn|tunnel|profile|priority|policy|route|wireguard|amnezia|openvpn|kill_switch|fallback/) print $0
            if (name ~ /^(vpn-client|vpn-policy|vpndashboard|wg-client|ovpn-client|awg-client|wireguard|openvpn|amneziawg|ipsec|vless|reality|openconnect|pptp|l2tp|killswitch|kill_switch|protocol|tunnel|vpnpolicy|vpn_policy)$/) print $0
        }
    ' | sort -u
done

printf '\n%s\n' '[firewall_shape]'
for family_tool in iptables-save ip6tables-save; do
    command -v "$family_tool" >/dev/null || continue
    printf 'backend=%s\n' "$family_tool"
    "$family_tool" | awk '
        /^\*(raw|mangle|nat|filter|security)$/ { table=substr($0,2); next }
        /^-A / && table != "" {
            counts[table]++
            if ($2 ~ /^(INPUT|OUTPUT|FORWARD|PREROUTING|POSTROUTING)$/) {
                builtins[table " " $2]++
            } else if (tolower($2) ~ /vpn|wg_|dns|offload|policy|mwan|gl_/) {
                special[table]++
            }
            for (i=3; i<NF; i++) {
                if ($i == "--comment") break
                if ($i ~ /^--(mark|set-mark|set-xmark|nfmask|ctmask)$/ && $(i+1) ~ /^0x[0-9a-f]+(\/0x[0-9a-f]+)?$/) marks[table " " $i " " $(i+1)]++
                if (($i == "-j" || $i == "-g") && $(i+1) ~ /^(MARK|CONNMARK|FLOWOFFLOAD|DNAT|REDIRECT|TPROXY|DROP|REJECT)$/) targets[table " " $(i+1)]++
            }
        }
        END {
            for (key in counts) print "rules", key, counts[key]
            for (key in builtins) print "builtin_rules", key, builtins[key]
            for (key in special) print "vpn_dns_policy_offload_rules", key, special[key]
            for (key in marks) print "mark", key, marks[key]
            for (key in targets) print "target", key, targets[key]
        }
    ' | sort
done

printf '\n%s\n' '[dns_and_policy_shape]'
set +f
for path in /proc/[0-9]*/comm; do
    awk '/^(dnsmasq|AdGuardHome|dnsproxy|dnscrypt-proxy|stubby|smartdns|odhcpd|vpn-client|vpn-policy|mwan3track)$/ { print "process=" $0 }' "$path"
done | sort | uniq -c
set -f
for name in vpntunnel vpn_client vpnclient vpnpolicy vpn-policy vpn_policy glvpn glconfig network firewall dhcp; do
    [ -r "/etc/config/$name" ] || continue
    printf 'schema=%s\n' "$name"
    awk '
        $1 ~ /^#|^$/ { next }
        $1 ~ /^(config|option|list)$/ {
            name=$2
            gsub(/["\047]/, "", name)
            if (name ~ /^(config|settings|global|general|policy|rule|rule6|policy_rule|route|route6|tunnel|vpn|vpn_client|vpn_server|interface|group|profile|service|source|target|dest|from|to|type|proto|protocol|vpn_type|enabled|disabled|enable|disabled|kill_switch|killswitch|strict|fallback|priority|index|table|mark|fwmark|mode|device|network|devices|networks|mac|macs|ip|ips|domain|domains|domain_ip|ipset|list|mask|dns|dnsmasq|server|noresolv|flow_offloading|flow_offloading_hw|include|defaults|zone|forwarding|redirect|masq|lan|wan)$/) {
                if ($1 == "config") section=name
                key=$1 == "config" ? "config " name : section " " $1 " " name
                fields[key]++
            } else if ($1 == "config") section=""
        }
        END { for (key in fields) print key, fields[key] }
    ' "/etc/config/$name" | sort
done
printf '%s\n' 'GLINET_REALITY_DASHBOARD_END'
