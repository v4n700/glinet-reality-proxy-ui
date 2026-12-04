#!/bin/sh

# Read only. Output fixed labels, enum values, and counts.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
exec 2>/dev/null

[ "$(cat /tmp/sysinfo/model)" = 'GL.iNet GL-MT6000' ] || exit 1
[ "$(cat /etc/glversion)" = 4.11.3 ] || exit 1
. /lib/functions.sh

destination_counts() {
    awk '
        function ipv4(s, a, n, i) {
            n = split(s, a, "[.]")
            if (n != 4) return 0
            for (i = 1; i <= n; i++)
                if (a[i] !~ /^[0-9]+$/ || length(a[i]) > 3 || a[i]+0 > 255) return 0
            return 1
        }
        {
            sub(/#.*/, "")
            sub(/^[[:space:]]+/, "")
            sub(/[[:space:]]+$/, "")
            if (!length($0)) next
            valid++
            value = tolower($0)
            if (value in seen) duplicates++
            seen[value] = 1
            parts = split(value, cidr, "/")
            if (parts <= 2 && ipv4(cidr[1]) &&
                (parts == 1 || (cidr[2] ~ /^[0-9]+$/ && cidr[2]+0 <= 32))) v4++
            else if (parts <= 2 && cidr[1] ~ /:/ && cidr[1] ~ /^[0-9a-f:.]+$/ &&
                (parts == 1 || (cidr[2] ~ /^[0-9]+$/ && cidr[2]+0 <= 128))) v6++
            else if (value ~ /^(\*\.)?[a-z0-9_][a-z0-9_.-]*\.[a-z0-9_-]+\.?$/) domain++
            else other++
        }
        END { printf "entries=%d domains=%d ipv4=%d ipv6=%d other=%d duplicate-lines=%d\n",
            valid, domain, v4, v6, other, duplicates }
    '
}

report_file() {
    local kind path basename resolved bytes
    kind=$1
    path=$2
    basename=${path#/etc/domain_mac_list/}
    printf 'rule %d %s=' "$ordinal" "$kind"
    case "$path:$basename" in
        :) printf 'none\n'; return ;;
        /etc/domain_mac_list/dst_net*:dst_net*) ;;
        *) printf 'unrecognized\n'; return ;;
    esac
    case "$basename" in
        *[!a-zA-Z0-9_.-]*) printf 'unrecognized\n'; return ;;
    esac
    if [ ! -e "$path" ] && [ ! -L "$path" ]; then
        printf 'missing\n'
        return
    fi
    resolved=$(readlink -f "$path")
    basename=${resolved#/etc/domain_mac_list/}
    case "$resolved:$basename" in
        /etc/domain_mac_list/dst_net*:dst_net*) ;;
        *) printf 'outside-vendor-directory\n'; return ;;
    esac
    case "$basename" in
        *[!a-zA-Z0-9_.-]*) printf 'outside-vendor-directory\n'; return ;;
    esac
    if [ ! -e "$resolved" ]; then
        printf 'missing\n'
    elif [ ! -f "$resolved" ] || [ ! -r "$resolved" ]; then
        printf 'unreadable\n'
    else
        bytes=$(wc -c < "$resolved")
        if [ "$bytes" -le 4194304 ]; then
            printf 'vendor lines=%d bytes=%d ' "$(wc -l < "$resolved")" "$bytes"
            destination_counts < "$resolved"
            if [ -n "$dashboard_list" ] && [ "$(cat "$resolved")" = "$dashboard_list" ]; then
                printf 'rule %d dashboard-matches=%s\n' "$ordinal" "$kind"
            fi
        else
            printf 'oversized\n'
        fi
    fi
}

report_dashboard() {
    local tunnel index field found reported
    tunnel=$1
    dashboard_list=
    case "$tunnel" in ''|*[!0-9]*) return ;; esac
    [ -n "$rpc" ] || return
    index=0
    while [ "$index" -lt 16 ]; do
        field="$rpc_path[$index]"
        found=$(printf '%s\n' "$rpc" | jsonfilter -e "$field.tunnel_id")
        if [ "$found" = "$tunnel" ]; then
            dashboard_list=$(printf '%s\n' "$rpc" | jsonfilter -e "$field.to.domain_list")
            reported=$(printf '%s\n' "$rpc" | jsonfilter -e "$field.to.domain_list_len")
            printf 'rule %d dashboard ' "$ordinal"
            printf '%s\n' "$dashboard_list" | destination_counts
            case "$reported" in
                ''|*[!0-9]*) ;;
                *) printf 'rule %d dashboard-reported=%d\n' "$ordinal" "$reported" ;;
            esac
            return
        fi
        index=$((index + 1))
    done
    printf 'rule %d dashboard=unmatched\n' "$ordinal"
}

print_destination() {
    printf '%s\n' "$1"
}

report_rule() {
    local enabled manual url cache tunnel selector set dns_count members source mode inline dashboard_list
    config_get_bool enabled "$1" enabled 0
    [ "$enabled" -eq 1 ] || return 0
    ordinal=$((ordinal + 1))
    config_get manual "$1" to_manual
    config_get url "$1" to_url
    config_get cache "$1" to_list_external
    config_get tunnel "$1" tunnel_id
    config_get selector "$1" to_type
    config_get set "$1" to
    case "$selector" in ipset|domain|domain_ip|ip|default|device) ;; *) selector=other ;; esac
    case "$url" in https://*) source=https ;; http://*) source=http ;; '') source=none ;; *) source=other ;; esac
    case "$manual" in 0) mode=url ;; 1) mode=manual ;; *) mode=unspecified ;; esac
    printf 'rule %d mode=%s source=%s selector=%s\n' "$ordinal" "$mode" "$source" "$selector"

    report_dashboard "$tunnel"
    printf 'rule %d uci-inline ' "$ordinal"
    config_get inline "$1" to_domain_ip_LENGTH
    if [ -n "$inline" ]; then
        config_list_foreach "$1" to_domain_ip print_destination | destination_counts
    else
        config_get inline "$1" to_domain_ip
        printf '%s\n' "$inline" | destination_counts
    fi
    report_file cache "$cache"
    case "$tunnel" in
        ''|*[!0-9]*) ;;
        *)
            report_file vendor-manual "/etc/domain_mac_list/dst_net${tunnel}_manual"
            if [ "$cache" != "/etc/domain_mac_list/dst_net$tunnel" ]; then
                report_file vendor-default "/etc/domain_mac_list/dst_net$tunnel"
            fi ;;
    esac

    set=${set#!}
    case "$set" in ''|-*|*[!a-zA-Z0-9_.-]*) return 0 ;; esac
    [ "$selector" = ipset ] || return 0
    members=$(ipset list "$set" -terse | awk '/^Number of entries: [0-9]+$/ {print $4; exit}')
    if [ -n "$members" ]; then
        printf 'rule %d runtime-ipset=%d\n' "$ordinal" "$members"
    fi
    if [ -r /var/run/dnsmasq/via_domain ]; then
        dns_count=$(awk -F/ -v set="$set" '
            /^ipset=\// {
                n = split($NF, sets, ",")
                for (i = 1; i <= n; i++) if (sets[i] == set) targets[$2] = 1
            }
            END { for (target in targets) count++; print count + 0 }
        ' /var/run/dnsmasq/via_domain)
        printf 'rule %d runtime-dns-entries=%d\n' "$ordinal" "$dns_count"
    fi
    return 0
}

printf 'GLINET_REALITY_ROUTES_V1\n[route_sources]\n'
rpc=$(ubus -t 5 call gl-session call '{"module":"vpn-client","func":"get_tunnel","params":{}}')
rpc_path='@.result.tunnels'
if [ -z "$(printf '%s\n' "$rpc" | jsonfilter -e "$rpc_path")" ]; then
    rpc_path='@.tunnels'
fi
if [ -n "$(printf '%s\n' "$rpc" | jsonfilter -e "$rpc_path")" ]; then
    printf 'dashboard-rpc=available\n'
else
    rpc=
    printf 'dashboard-rpc=unavailable\n'
fi
ordinal=0
config_load route_policy || exit 1
config_foreach report_rule rule
printf 'active-rules=%d\nGLINET_REALITY_ROUTES_END\n' "$ordinal"
