# Called by the tunnel worker in its network namespace. The caller supplies
# normalized addresses, validated plan files, and a private work directory.

lan_iptables() {
    local binary
    binary=$1
    shift
    "$binary" -w 2 "$@"
}

# Reserve the names before making changes. Every attempted mutation has a
# recoverable inverse before it touches the kernel.
lan_preflight() {
    local family binary selected present rules table_name
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then binary=iptables; selected=$lan_set4
        else binary=ip6tables; selected=$lan_set6; fi
        rules=$(lan_policy_rules "$family") || return 1
        [ "$rules" = "0 0 0 0 0" ] || return 1
        present=$(lan_table_routes "$family" "$lan_table") || return 1
        [ -z "$present" ] || return 1
        present=$(ipset list -n) || return 1
        if printf '%s\n' "$present" | grep -Fxq "$selected"; then return 1; fi
        for table_name in filter mangle nat; do
            rules=$(lan_iptables "$binary" -t "$table_name" -S) || return 1
            case "$rules" in *"$lan_tag"*) return 1 ;; esac
        done
    done
}

lan_table_routes() {
    local routes
    routes=$(ip -N "-$1" route show table all) || return 1
    printf '%s\n' "$routes" | awk -v id="$2" '
        { for (i=1; i<NF; i++) if ($i=="table" && $(i+1)==id) { print; break } }
    '
}

# Report whether the exact route/rule is absent, owned, or accompanied by a
# conflicting entry. An extra selector may match an unqualified delete.
lan_policy_routes() {
    local family default routes
    family=$1
    if [ "$family" = 4 ]; then default=0.0.0.0/0; else default=::/0; fi
    routes=$(lan_table_routes "$family" "$lan_table") || return 1
    # ip -N can print RTN_LOCAL (2) in place of its name.
    printf '%s\n' "$routes" | awk -v prefix="$default" '
        NF {
            total++
            if (($1=="local" || $1=="2") && ($2=="default" || $2==prefix) && $3=="dev" && $4=="lo") owned++
        }
        END { print owned+0, total+0 }
    '
}

lan_policy_rules() {
    local family rules
    family=$1
    rules=$(ip -N "-$family" rule show) || return 1
    printf '%s\n' "$rules" | awk -v priority="$lan_priority:" -v device="$lan_device" \
        -v mark="$lan_mark" -v markValue="${lan_mark%/*}" -v table="$lan_table" '
        NF {
            if ($1==priority) total++
            m=d=t=f=0
            fields=NF
            for (i=2; i<NF; i++) {
                if ($i=="fwmark") {
                    if ($(i+1)==mark) m=1
                    if (m || $(i+1)==markValue) markRefs++
                }
                if ($i=="iif" && $(i+1)==device) {
                    d=1
                    if ($(i+2)=="[detached]") fields--
                }
                if ($i=="lookup" && $(i+1)==table) { t=1; tableRefs++ }
                if ($i=="from" && $(i+1)=="all") f=1
            }
            if ($1==priority && m && d && t) {
                matching++
                if (f && fields==9) exact++
            }
        }
        END { print exact+0, matching+0, total+0, tableRefs+0, markRefs+0 }
    '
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
    mv -f "$journal.next" "$journal.intent" || return 1
    local result
    if "$command" "$@"; then
        mv -f "$journal.intent" "$journal"
    else
        result=$?
        # A killed command may have reached the kernel without reporting success.
        if [ "$result" -lt 128 ]; then rm -f "$journal.intent"; fi
        return 1
    fi
}

lan_undo_entry() {
    local command binary table_name operation chain rules target
    command=$1
    shift
    if [ "$command" = ip ]; then
        lan_undo_policy_route "$@"
        return
    fi
    if "$command" "$@"; then return 0; fi
    case "$command" in
        lan_iptables)
            binary=$1 table_name=$3 operation=$4 chain=$5
            rules=$(lan_iptables "$binary" -t "$table_name" -S) || return 1
            if ! printf '%s\n' "$rules" | awk -v chain="$chain" '
                ($1 == "-N" || $1 == "-P") && $2 == chain { found = 1 }
                END { exit !found }
            '; then return 0; fi
            [ "$operation" = -D ] || return 1
            shift 5
            lan_iptables "$binary" -t "$table_name" -C "$chain" "$@" && return 1
            [ "$?" -eq 1 ] ;;
        ipset)
            target=$2
            rules=$(ipset list -n) || return 1
            ! printf '%s\n' "$rules" | grep -Fxq "$target" ;;
        *) return 1 ;;
    esac
}

lan_undo_policy_route() {
    local family status lookup
    family=${1#-}
    case "$2 $3 $4" in
        'rule del pref') lookup=lan_policy_rules ;;
        'route del local') lookup=lan_policy_routes ;;
        *) return 1 ;;
    esac
    status=$("$lookup" "$family") || return 1
    case "$status" in
        '0 '*) return 0 ;;
        '1 1 '*) ;;
        '1 '*) [ "$lookup" = lan_policy_routes ] || return 1 ;;
        *) return 1 ;;
    esac
    if ip "$@"; then return 0; fi
    status=$("$lookup" "$family") || return 1
    case "$status" in '0 '*) return 0 ;; *) return 1 ;; esac
}

lan_undo() (
    local journal line
    set -f
    journal=$1
    if [ -f "$journal.intent" ]; then mv -f "$journal.intent" "$journal" || return 1; fi
    [ -f "$journal" ] || return 0
    while IFS= read -r line; do
        set -- $line
        lan_undo_entry "$@" || return 1
        # Retain the remaining commands if a later undo fails.
        tail -n +2 "$journal" > "$journal.next" && mv -f "$journal.next" "$journal" || return 1
    done < "$journal"
    rm -f "$journal"
)

lan_owned_iptables() {
    local family binary table_name rules selected
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then binary=iptables selected=$lan_set4; else binary=ip6tables selected=$lan_set6; fi
        for table_name in filter mangle nat; do
            rules=$(lan_iptables "$binary" -t "$table_name" -S) || return 1
            printf '%s\n' "$rules" | awk -v tag="$lan_tag" -v binary="$binary" -v table="$table_name" -v selected="$selected" '
                function owned(name) {
                    gsub(/^"|"$/, "", name)
                    return name==tag || name==tag "t" || name==tag "u"
                }
                $1=="-N" && owned($2) { print binary, table, $0 }
                $1=="-A" {
                    matchRule=owned($2)
                    for (i=3; i<NF; i++) {
                        if (($i=="-j" || $i=="-g" || $i=="--comment") && owned($(i+1))) matchRule=1
                        if (selected!="" && $(i+1)==selected && ($i=="--match-set" || $i=="--add-set" || $i=="--del-set")) matchRule=1
                    }
                    if (matchRule) print binary, table, $0
                }
            ' || return 1
        done
    done
}

# Store the kernel's normalized rule syntax and order once the complete journal
# is present. Renewals then need one read per table, even with many MAC rules.
lan_record_firewall() {
    local journal expected actual next
    for journal do
        [ -s "$journal" ] && [ ! -e "$journal.intent" ] || return 1
    done
    next=$lan_work/firewall.policy.next
    expected=$(awk '$1=="lan_iptables" { count++ } END { print count+0 }' "$@") &&
        lan_owned_iptables > "$next" &&
        actual=$(awk 'NF { count++ } END { print count+0 }' "$next") &&
        [ "$expected" -gt 0 ] && [ "$actual" -eq "$expected" ] &&
        mv -f "$next" "$lan_work/firewall.policy"
}

lan_check_firewall() {
    local current saved
    saved=$(cat "$lan_work/firewall.policy") &&
        current=$(lan_owned_iptables) &&
        [ -n "$saved" ] && [ "$current" = "$saved" ]
}

lan_check_destination_set() {
    local family selected kind host pool saved
    family=$1 selected=$2
    if [ "$family" = inet ]; then kind=ipv4 host=32; else kind=ipv6 host=128; fi
    pool=/dev/null
    if [ "$family" = inet ] && lan_domain_aliases; then pool=$lan_work/domain-alias-pool; fi
    saved=$lan_work/destination-set.policy.next
    ipset save "$selected" > "$saved" || return 1
    awk -v family="$family" -v selected="$selected" -v kind="$kind" -v host="$host" '
        function normalized(address) {
            sub("/" host "$", "", address)
            return address
        }
        FILENAME==ARGV[1] {
            if ($1==kind) expected[normalized($2)]=1
            if ($1=="domain" && ARGV[2]=="/dev/null") dynamic=1
            next
        }
        FILENAME==ARGV[2] {
            if (NF==1) expected[normalized($1)]=1
            else invalid=1
            next
        }
        $1=="create" && $2==selected && $3=="hash:net" && $4=="family" && $5==family { sets++; next }
        $1=="add" && $2==selected && NF==3 {
            address=normalized($3)
            if (address in expected) delete expected[address]
            else if (!dynamic) invalid=1
            next
        }
        { invalid=1 }
        END {
            for (missing in expected) invalid=1
            exit (invalid || sets!=1)
        }
    ' "$lan_work/destinations" "$pool" "$saved"
}

lan_check_policy_routes() {
    local family status
    for family in 4 ${lan_address6:+6}; do
        status=$(lan_policy_rules "$family") && [ "$status" = "1 1 1 1 1" ] &&
            status=$(lan_policy_routes "$family") && [ "$status" = "1 1" ] || return 1
    done
    if ! lan_all_targets; then
        lan_check_destination_set inet "$lan_set4" || return 1
        if [ -n "$lan_address6" ]; then lan_check_destination_set inet6 "$lan_set6" || return 1; fi
    fi
}

lan_check_released() {
    local family status sets
    lan_check_firewall_released || return 1
    sets=$(ipset list -n) || return 1
    if printf '%s\n' "$sets" | grep -Fxq "$lan_set4"; then return 1; fi
    if [ -n "$lan_address6" ] && printf '%s\n' "$sets" | grep -Fxq "$lan_set6"; then return 1; fi
    for family in 4 ${lan_address6:+6}; do
        status=$(lan_policy_rules "$family") || return 1
        case "$status" in '0 '*) ;; *) return 1 ;; esac
        status=$(lan_policy_routes "$family") || return 1
        case "$status" in '0 '*) ;; *) return 1 ;; esac
    done
}

lan_check_firewall_released() {
    local current
    current=$(lan_owned_iptables) && [ -z "$current" ]
}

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

lan_all_targets() {
    [ -f "$lan_work/target-mode" ] && grep -qx all "$lan_work/target-mode"
}

lan_domain_aliases() {
    [ -f "$lan_work/domain-alias-pool" ]
}

lan_guard_owns_dns() {
    [ -f "$lan_work/guard-domain-dns" ]
}

lan_insert_targets() {
    local journal binary table_name chain selected
    journal=$1 binary=$2 table_name=$3 chain=$4 selected=$5
    shift 5
    if ! lan_all_targets; then set -- -m set --match-set "$selected" dst "$@"; fi
    lan_insert "$journal" "$binary" "$table_name" "$chain" "$@"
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
    local output kind destination sets local_domain
    case "${lan_dns_user:-root}" in root|dnsmasq) ;; *) return 1 ;; esac
    output=$lan_work/dnsmasq.conf
    sets=$lan_set4${lan_address6:+,$lan_set6}
    cat > "$output" <<EOF
keep-in-foreground
user=${lan_dns_user:-root}
no-resolv
no-hosts
no-poll
${lan_dns_bind:-bind-interfaces}
cache-size=0
listen-address=$lan_address4${lan_address6:+,$lan_address6},127.0.0.1
port=$lan_dns_port
pid-file=$lan_work/dnsmasq.pid
log-facility=-
EOF
    if lan_all_targets; then
        local_domain=$(uci -q get 'dhcp.@dnsmasq[0].domain' || :)
        case "$local_domain" in *[!a-zA-Z0-9._-]*) return 1 ;; esac
        {
            printf 'server=127.0.0.1#%s\nserver=//%s#53\nbogus-priv\n' "$lan_xray_dns_port" "$lan_address4"
            if [ -n "$local_domain" ]; then printf 'server=/%s/%s#53\n' "$local_domain" "$lan_address4"; fi
        } >> "$output"
        "$lan_dnsmasq" --test --conf-file="$output"
        return
    fi
    [ ! -e "$lan_work/target-mode" ] || return 1
    printf 'server=%s#53\n' "$lan_address4" >> "$output"
    while read -r kind destination; do
        if [ "$kind" = domain ]; then
            if lan_domain_aliases; then
                printf 'server=/%s/127.0.0.1#%s\n' "$destination" "$((lan_proxy4 + 4))"
            else
                printf 'ipset=/%s/%s\nserver=/%s/127.0.0.1#%s\n' \
                    "$destination" "$sets" "$destination" "$lan_xray_dns_port"
            fi
        fi
    done < "$lan_work/destinations" >> "$output"
    "$lan_dnsmasq" --test --conf-file="$output"
}

lan_prepare() {
    local guard selected binary family subnet default proxy_port address transport
    guard=$lan_work/guard.undo
    if ! lan_all_targets; then lan_prepare_sets "$guard" || return 1; fi
    for family in 4 ${lan_address6:+6}; do
        if [ "$family" = 4 ]; then
            binary=iptables selected=$lan_set4 subnet=$lan_subnet4 default=0.0.0.0/0 proxy_port=$lan_proxy4 address=$lan_address4
        else
            binary=ip6tables selected=$lan_set6 subnet=$lan_subnet6 default=::/0 proxy_port=$lan_proxy6 address=$lan_address6
        fi
        lan_chain "$guard" "$binary" filter "$lan_tag" &&
            lan_sources "$guard" "$binary" filter "$lan_tag" -j DROP < "$lan_work/source" &&
            lan_insert_targets "$guard" "$binary" filter FORWARD "$selected" -i "$lan_device" ! -d "$subnet" \
                -m addrtype --dst-type UNICAST -j "$lan_tag" || return 1
        for transport in tcp udp; do
            if ! lan_guard_owns_dns && { lan_all_targets || lan_domain_aliases; }; then
                # The classifier accepts redirected DNS on its own port. Block pre-existing
                # flows to the router's stock DNS service for the selected LAN clients.
                lan_insert "$guard" "$binary" filter INPUT -i "$lan_device" -d "$address" -p "$transport" \
                    --dport 53 -j "$lan_tag" || return 1
            fi
            lan_insert "$guard" "$binary" filter INPUT -m addrtype --dst-type LOCAL -p "$transport" \
                --dport "$proxy_port" -m comment --comment "$lan_tag" -j DROP || return 1
            if ! lan_guard_owns_dns; then
                lan_restrict_dns_port "$guard" "$binary" "$address" "$transport" || return 1
            fi
        done
        lan_change "$guard" ip "-$family" route del local "$default" dev lo table "$lan_table" -- \
            "-$family" route add local "$default" dev lo table "$lan_table" &&
            lan_change "$guard" ip "-$family" rule del pref "$lan_priority" iif "$lan_device" fwmark "$lan_mark" lookup "$lan_table" -- \
                "-$family" rule add pref "$lan_priority" iif "$lan_device" fwmark "$lan_mark" lookup "$lan_table" || return 1
    done
}

lan_prepare_sets() {
    local guard kind destination pool
    guard=$1
    lan_change "$guard" ipset destroy "$lan_set4" -- create "$lan_set4" hash:net family inet maxelem 65536 || return 1
    if [ -n "$lan_address6" ]; then
        lan_change "$guard" ipset destroy "$lan_set6" -- create "$lan_set6" hash:net family inet6 maxelem 65536 || return 1
    fi
    if lan_domain_aliases; then
        read -r pool < "$lan_work/domain-alias-pool" && ipset add "$lan_set4" "$pool" || return 1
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
}

lan_restrict_dns_port() {
    lan_insert "$1" "$2" filter INPUT '!' -i lo -d "$3" -p "$4" --dport "$lan_dns_port" \
        -m comment --comment "$lan_tag" -j DROP
}

lan_redirect_dns() {
    local journal binary address translated transport dns_chain
    journal=$1 binary=$2 address=$3 translated=$4 transport=$5
    # Separate protocol chains keep the exclusion RETURN local.
    dns_chain=$lan_tag${transport%??}
    lan_chain "$journal" "$binary" nat "$dns_chain" &&
        lan_sources "$journal" "$binary" nat "$dns_chain" -p "$transport" -j DNAT \
            --to-destination "$translated" < "$lan_work/source" &&
        lan_insert "$journal" "$binary" filter INPUT -i "$lan_device" -d "$address" -p "$transport" \
            --dport "$lan_dns_port" -m conntrack --ctstate DNAT --ctdir ORIGINAL --ctorigdst "$address" \
            --ctorigdstport 53 -m comment --comment "$lan_tag" -j ACCEPT &&
        lan_insert "$journal" "$binary" nat PREROUTING -i "$lan_device" -d "$address" -p "$transport" \
            --dport 53 -j "$dns_chain"
}

lan_activate() {
    local active selected binary family subnet address translated proxy_port proxy_address transport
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
        lan_insert_targets "$active" "$binary" filter INPUT "$selected" -i "$lan_device" -m mark --mark "$lan_mark" \
            -m addrtype ! --dst-type LOCAL -m comment --comment "$lan_tag" -j ACCEPT || return 1
        for transport in tcp udp; do
            lan_sources "$active" "$binary" mangle "$lan_tag" -p "$transport" -j TPROXY \
                --on-ip "$proxy_address" --on-port "$proxy_port" --tproxy-mark "$lan_mark" < "$lan_work/source" || return 1
            if ! lan_guard_owns_dns; then
                lan_redirect_dns "$active" "$binary" "$address" "$translated" "$transport" || return 1
            fi
        done
        lan_insert_targets "$active" "$binary" mangle PREROUTING "$selected" -i "$lan_device" ! -d "$subnet" \
            -m addrtype --dst-type UNICAST -j "$lan_tag" || return 1
    done
}

lan_guard_dns() {
    local action transport id
    action=$1
    lan_work=$2 lan_device=$3 lan_address4=$4 lan_proxy4=$5
    lan_dns_port=$((lan_proxy4 + 3))
    id=$6
    lan_tag=gd_$id lan_subnet4=$7 lan_address6= lan_set4= lan_dns_bind=bind-dynamic lan_dnsmasq=/usr/sbin/dnsmasq lan_dns_user=dnsmasq
    case "$action" in
        prepare)
            lan_dns_config &&
                printf 'host-record=health.%s.invalid,127.0.0.1\n' "$id" >> "$lan_work/dnsmasq.conf" || return 1
            for transport in tcp udp; do
                lan_restrict_dns_port "$lan_work/dns.undo" iptables "$lan_address4" "$transport" || return 1
            done ;;
        apply)
            for transport in tcp udp; do
                lan_redirect_dns "$lan_work/dns.undo" iptables "$lan_address4" "$lan_address4:$lan_dns_port" "$transport" || return 1
            done
            lan_record_firewall "$lan_work/dns.undo" || return 1
            if [ "$(head -n 1 "$lan_work/source")" = all ]; then clear_original_dns; fi ;;
        check) lan_check_firewall ;;
        revert)
            lan_undo "$lan_work/dns.undo" && lan_check_firewall_released && lan_clear_dns ;;
        *) return 2 ;;
    esac
}

clear_original_dns() {
    local proto remaining
    for proto in tcp udp; do
        set -- -f ipv4 -p "$proto" --orig-src "$lan_subnet4" --orig-dst "$lan_address4" --dport 53 \
            --reply-src "$lan_address4" --reply-port-src 53
        conntrack -D "$@" >/dev/null 2>&1 || :
        remaining=$(conntrack -L "$@" 2>/dev/null) || return 1
        [ -z "$remaining" ] || return 1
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
