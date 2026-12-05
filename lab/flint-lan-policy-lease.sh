#!/bin/sh

set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
umask 077

mode=$1 lease=$2 lan_device=$3 lan_subnet4=$4 lan_address4=$5
lan_proxy4=$6 lan_dns_port=$7 token=$8 lifetime=$9 lan_dnsmasq=${10}
case "$lease" in /tmp/glinet-reality-policy.??????/lease) ;; *) exit 2 ;; esac
[ -d "$lease" ] && [ ! -L "$lease" ] || exit 2
case "$lan_device" in ''|-*|*[!a-zA-Z0-9_.-]*) exit 2 ;; esac
case "$lan_address4:$lan_subnet4" in *[!0-9./:]*) exit 2 ;; esac
case "$token" in *[!0-9a-f]*) exit 2 ;; esac
[ "${#token}" -eq 24 ] || exit 2
[ "$lan_dnsmasq" = /usr/sbin/dnsmasq ] || exit 2
for port in "$lan_proxy4" "$lan_dns_port"; do
    case "$port" in ''|*[!0-9]*) exit 2 ;; esac
    [ "$port" -ge 1024 ] && [ "$port" -lt 65535 ] || exit 2
done
case "$lifetime" in ''|*[!0-9]*) exit 2 ;; esac
[ "$lifetime" -ge 15 ] && [ "$lifetime" -le 180 ] || exit 2

scratch=${lease%/lease}
lan_work=$lease
lan_address6=
lan_tag=gr_$token
lan_set4=glr_$token
lan_priority=10
lan_table=1800
lan_mark=0x80/0x80
lan_xray_dns_port=$((lan_proxy4 + 1))
if [ -f "$scratch/packaged" ]; then lan_dns_user=dnsmasq; fi
. "$scratch/lease-clock.sh"
. "$scratch/lan-policy.sh"

prepare() {
    [ "$(state)" = armed ] && before_deadline && lan_preflight || return 1
    cp "$scratch/destinations" "$lease/destinations" &&
        { if [ -r "$scratch/source" ]; then cp "$scratch/source" "$lease/source"; else printf 'all\n' > "$lease/source"; fi; } &&
        { if [ -f "$scratch/target-mode" ]; then cp "$scratch/target-mode" "$lease/target-mode"; fi; } &&
        { if [ -f "$scratch/domain-alias-pool" ]; then cp "$scratch/domain-alias-pool" "$lease/domain-alias-pool"; fi; } &&
        { if [ -f "$scratch/guard-domain-dns" ]; then cp "$scratch/guard-domain-dns" "$lease/guard-domain-dns"; else lan_dns_config; fi; } &&
        set_state preparing &&
        lan_prepare &&
        set_state prepared
}

apply() {
    [ "$(state)" = prepared ] && before_deadline &&
        set_state applying &&
        lan_activate &&
        { if ! lan_guard_owns_dns && [ "$(head -n 1 "$lease/source")" = all ]; then clear_original_dns; fi; } &&
        lan_record_firewall "$lease/guard.undo" "$lease/active.undo" &&
        lan_check_policy_routes &&
        before_deadline &&
        set_state active
}

renew_active() {
    [ "$(state)" = active ] && before_deadline &&
        lan_check_firewall && lan_check_policy_routes && renew
}

stop_processes() {
    local name exe pid running config
    running=no
    for name in xray doh classifier; do
        [ -r "$lease/$name.pid" ] || continue
        read -r pid < "$lease/$name.pid" || return 1
        case "$pid" in ''|*[!0-9]*) return 1 ;; esac
        case "$name" in
            xray)
                exe=$scratch/xray
                if [ -f "$scratch/packaged" ]; then
                    exe=/usr/libexec/glinet-reality/xray
                    config=$scratch/xray.json
                fi ;;
            doh) exe=$scratch/helper ;;
            classifier) exe=$lan_dnsmasq ;;
        esac
        [ "$(readlink "/proc/$pid/exe" 2>/dev/null || :)" = "$exe" ] || continue
        if [ "$name" = classifier ]; then
            tr '\000' '\n' < "/proc/$pid/cmdline" | grep -Fxq -- "--conf-file=$lease/dnsmasq.conf" || continue
        fi
        if [ "$name" = xray ] && [ -f "$scratch/packaged" ]; then
            tr '\000' '\n' < "/proc/$pid/cmdline" | grep -Fxq -- "$config" || continue
        fi
        kill -TERM "$pid" || return 1
        running=yes
    done
    [ "$running" = no ]
}

revert() {
    case "$(state)" in
        reverted) return 0 ;;
        armed) stop_processes && set_state reverted; return ;;
    esac
    if [ "$(state)" != "network-reverted" ]; then
        lan_undo "$lease/active.undo" && { lan_guard_owns_dns || lan_clear_dns; } &&
            stop_processes && lan_undo "$lease/guard.undo" &&
            lan_check_released && set_state network-reverted || return 1
    fi
    set_state reverted
}

case "$mode" in
    watch)
        watch || exit 1
        if [ -r "$lease/controller.pid" ]; then
            read -r controller < "$lease/controller.pid" || exit 1
            case "$controller" in ''|*[!0-9]*) exit 1 ;; esac
            if [ ! -e "/proc/$controller" ]; then rm -rf -- "$scratch"; fi
        fi ;;
    prepare) locked prepare ;;
    apply) locked apply ;;
    renew) [ -f "$scratch/packaged" ] && locked renew_active ;;
    revert) locked revert ;;
    *) exit 2 ;;
esac
