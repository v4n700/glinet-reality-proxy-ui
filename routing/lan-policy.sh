# Called by the tunnel worker in its network namespace. The caller supplies
# normalized addresses, validated plan files, and a private work directory.

lan_iptables() {
    local binary
    binary=$1
    shift
    "$binary" -w 2 "$@"
}

# Reserve the names before making changes. Undo entries are added only after
# the corresponding kernel operation succeeds.
lan_preflight() {
    local family binary selected present rules table_name
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then binary=iptables; selected=$lan_set4
        else binary=ip6tables; selected=$lan_set6; fi
        rules=$(ip "-$family" rule show pref "$lan_priority") || return 1
        [ -z "$rules" ] || return 1
        present=$(ip "-$family" route show table all) || return 1
        if printf '%s\n' "$present" | awk -v id="$lan_table" '
            { for (i=1; i<NF; i++) if ($i=="table" && $(i+1)==id) found=1 }
            END { exit !found }
        '; then return 1; fi
        present=$(ipset list -n) || return 1
        if printf '%s\n' "$present" | grep -Fxq "$selected"; then return 1; fi
        for table_name in filter mangle nat; do
            rules=$(lan_iptables "$binary" -t "$table_name" -S) || return 1
            case "$rules" in *"$lan_tag"*) return 1 ;; esac
        done
    done
}

# Each journal entry is one fixed command followed by normalized arguments.
# No entry is evaluated by the shell. New entries are prepended for LIFO undo.
lan_change() {
    local journal command
    journal=$1 command=$2
    shift 2
    local undo=
    while [ "$1" != -- ]; do
        undo="$undo $1"
        shift
    done
    shift
    printf '%s%s\n' "$command" "$undo" > "$journal.next" || return 1
    if [ -f "$journal" ]; then cat "$journal" >> "$journal.next" || return 1; fi
    "$command" "$@" || return 1
    if mv -f "$journal.next" "$journal"; then return 0; fi
    (
        set -f
        set -- $undo
        "$command" "$@"
    ) || :
    return 1
}

lan_undo() (
    local journal line command
    set -f
    journal=$1
    [ -f "$journal" ] || return 0
    while IFS= read -r line; do
        set -- $line
        command=$1
        shift
        "$command" "$@" || return 1
        # Retain the remaining commands if a later undo fails.
        tail -n +2 "$journal" > "$journal.next" && mv -f "$journal.next" "$journal" || return 1
    done < "$journal"
    rm -f "$journal"
)

lan_chain() {
    local journal binary table_name chain
    journal=$1 binary=$2 table_name=$3 chain=$4
    lan_change "$journal" lan_iptables "$binary" -t "$table_name" -X "$chain" -- "$binary" -t "$table_name" -N "$chain"
}

lan_insert() {
    local journal binary table_name chain
    journal=$1 binary=$2 table_name=$3 chain=$4
    shift 4
    lan_change "$journal" lan_iptables "$binary" -t "$table_name" -D "$chain" "$@" -- \
        "$binary" -t "$table_name" -I "$chain" "$@"
}

lan_append() {
    local journal binary table_name chain
    journal=$1 binary=$2 table_name=$3 chain=$4
    shift 4
    lan_change "$journal" lan_iptables "$binary" -t "$table_name" -D "$chain" "$@" -- \
        "$binary" -t "$table_name" -A "$chain" "$@"
}

lan_sources() {
    local journal binary table_name chain mode mac
    journal=$1 binary=$2 table_name=$3 chain=$4
    shift 4
    IFS= read -r mode || return 1
    case "$mode" in all|include|exclude) ;; *) return 1 ;; esac
    while IFS= read -r mac; do
        case "$mode" in
            include)
                lan_append "$journal" "$binary" "$table_name" "$chain" -m mac --mac-source "$mac" "$@" || return 1 ;;
            exclude)
                lan_append "$journal" "$binary" "$table_name" "$chain" -m mac --mac-source "$mac" -j RETURN || return 1 ;;
            *) return 1 ;;
        esac
    done
    if [ "$mode" != include ]; then
        lan_append "$journal" "$binary" "$table_name" "$chain" "$@" || return 1
    fi
}

lan_dns_config() {
    local output kind destination sets
    output=$lan_work/dnsmasq.conf
    sets=$lan_set4${lan_address6:+,$lan_set6}
    cat > "$output" <<EOF
keep-in-foreground
user=root
no-resolv
no-hosts
no-poll
bind-interfaces
cache-size=0
listen-address=$lan_address4${lan_address6:+,$lan_address6},127.0.0.1
port=$lan_dns_port
pid-file=$lan_work/dnsmasq.pid
log-facility=-
server=$lan_address4#53
EOF
    while read -r kind destination; do
        if [ "$kind" = domain ]; then
            printf 'ipset=/%s/%s\nserver=/%s/127.0.0.1#%s\n' \
                "$destination" "$sets" "$destination" "$lan_xray_dns_port"
        fi
    done < "$lan_work/destinations" >> "$output"
    "$lan_dnsmasq" --test --conf-file="$output"
}

lan_prepare() {
    local guard kind destination selected binary family subnet default proxy_port address transport
    guard=$lan_work/guard.undo
    lan_change "$guard" ipset destroy "$lan_set4" -- create "$lan_set4" hash:net family inet maxelem 65536 || return 1
    if [ -n "$lan_address6" ]; then
        lan_change "$guard" ipset destroy "$lan_set6" -- create "$lan_set6" hash:net family inet6 maxelem 65536 || return 1
    fi
    while read -r kind destination; do
        case "$kind" in
            ipv4) ipset add "$lan_set4" "$destination" || return 1 ;;
            ipv6)
                if [ -n "$lan_address6" ]; then ipset add "$lan_set6" "$destination" || return 1; fi ;;
            domain) : ;;
            *) return 1 ;;
        esac
    done < "$lan_work/destinations"
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then
            binary=iptables selected=$lan_set4 subnet=$lan_subnet4 default=0.0.0.0/0 proxy_port=$lan_proxy4 address=$lan_address4
        else
            binary=ip6tables selected=$lan_set6 subnet=$lan_subnet6 default=::/0 proxy_port=$lan_proxy6 address=$lan_address6
        fi
        lan_chain "$guard" "$binary" filter "$lan_tag" &&
            lan_sources "$guard" "$binary" filter "$lan_tag" -j DROP < "$lan_work/source" &&
            lan_insert "$guard" "$binary" filter FORWARD -i "$lan_device" ! -d "$subnet" \
                -m addrtype --dst-type UNICAST -m set --match-set "$selected" dst -j "$lan_tag" || return 1
        for transport in tcp udp; do
            lan_insert "$guard" "$binary" filter INPUT -m addrtype --dst-type LOCAL -p "$transport" \
                --dport "$proxy_port" -m comment --comment "$lan_tag" -j DROP &&
                lan_insert "$guard" "$binary" filter INPUT '!' -i lo -d "$address" -p "$transport" --dport "$lan_dns_port" \
                    -m comment --comment "$lan_tag" -j DROP || return 1
        done
        lan_change "$guard" ip "-$family" route del local "$default" dev lo table "$lan_table" -- \
            "-$family" route add local "$default" dev lo table "$lan_table" &&
            lan_change "$guard" ip "-$family" rule del pref "$lan_priority" iif "$lan_device" fwmark "$lan_mark" lookup "$lan_table" -- \
                "-$family" rule add pref "$lan_priority" iif "$lan_device" fwmark "$lan_mark" lookup "$lan_table" || return 1
    done
}

lan_activate() {
    local active selected binary family subnet address translated proxy_port proxy_address transport dns_chain
    active=$lan_work/active.undo
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then
            binary=iptables selected=$lan_set4 subnet=$lan_subnet4 address=$lan_address4
            translated=$lan_address4:$lan_dns_port proxy_port=$lan_proxy4 proxy_address=127.0.0.1
        else
            binary=ip6tables selected=$lan_set6 subnet=$lan_subnet6 address=$lan_address6
            translated=[$lan_address6]:$lan_dns_port proxy_port=$lan_proxy6 proxy_address=::1
        fi
        lan_chain "$active" "$binary" mangle "$lan_tag" || return 1
        lan_insert "$active" "$binary" filter INPUT -i "$lan_device" -m mark --mark "$lan_mark" \
            -m set --match-set "$selected" dst -m addrtype ! --dst-type LOCAL -m comment --comment "$lan_tag" -j ACCEPT || return 1
        for transport in tcp udp; do
            lan_sources "$active" "$binary" mangle "$lan_tag" -p "$transport" -j TPROXY \
                --on-ip "$proxy_address" --on-port "$proxy_port" --tproxy-mark "$lan_mark" < "$lan_work/source" || return 1
            # Separate protocol chains keep the exclusion RETURN local.
            dns_chain=$lan_tag${transport%??}
            lan_chain "$active" "$binary" nat "$dns_chain" &&
                lan_sources "$active" "$binary" nat "$dns_chain" -p "$transport" -j DNAT \
                    --to-destination "$translated" < "$lan_work/source" &&
                lan_insert "$active" "$binary" filter INPUT -i "$lan_device" -d "$address" -p "$transport" \
                    --dport "$lan_dns_port" -m conntrack --ctstate DNAT --ctdir ORIGINAL --ctorigdst "$address" \
                    --ctorigdstport 53 -m comment --comment "$lan_tag" -j ACCEPT &&
                lan_insert "$active" "$binary" nat PREROUTING -i "$lan_device" -d "$address" -p "$transport" \
                    --dport 53 -j "$dns_chain" || return 1
        done
        lan_insert "$active" "$binary" mangle PREROUTING -i "$lan_device" ! -d "$subnet" \
            -m addrtype --dst-type UNICAST -m set --match-set "$selected" dst -j "$lan_tag" || return 1
    done
}

lan_clear_dns() {
    local family address transport remaining
    for family in ipv4 ${lan_address6:+ipv6}; do
        if [ "$family" = ipv4 ]; then address=$lan_address4; else address=$lan_address6; fi
        for transport in tcp udp; do
            set -- -f "$family" -p "$transport" --orig-dst "$address" --dport 53 \
                --reply-src "$address" --reply-port-src "$lan_dns_port"
            conntrack -D "$@" >/dev/null 2>&1 || :
            remaining=$(conntrack -L "$@" 2>/dev/null) || return 1
            [ -z "$remaining" ] || return 1
        done
    done
}
