# Read the single positive destination list of the currently enabled VPN rule.
# Call before turning off the native VPN. Destinations go only to the caller.
stock_destination_list() (
    set +u
    . /lib/functions.sh
    entries=0
    source=
    active_set=
    find_stock_source() {
        local enabled selector list set
        config_get_bool enabled "$1" enabled 0
        [ "$enabled" -eq 1 ] || return 0
        entries=$((entries + 1))
        config_get selector "$1" to_type
        config_get list "$1" to_list_external
        config_get set "$1" to
        case "$set" in ''|-*|*[!a-zA-Z0-9_.-]*) return 0 ;; esac
        if [ "$selector" = ipset ]; then source=$list; active_set=$set; fi
    }
    config_load route_policy || exit 1
    config_foreach find_stock_source rule
    [ "$entries" -eq 1 ] || exit 1
    case "$source" in /etc/domain_mac_list/dst_net*) ;; *) exit 1 ;; esac
    resolved=$(readlink -f "$source") || exit 1
    case "$resolved" in /etc/domain_mac_list/dst_net*) ;; *) exit 1 ;; esac
    leaf=${resolved#/etc/domain_mac_list/}
    case "$leaf" in *[!a-zA-Z0-9_.-]*) exit 1 ;; esac
    [ -s "$resolved" ] && [ -f "$resolved" ] || exit 1
    case "${1:-list}" in
        list) cat -- "$resolved" ;;
        set) printf '%s\n' "$active_set" ;;
        *) exit 1 ;;
    esac
)
