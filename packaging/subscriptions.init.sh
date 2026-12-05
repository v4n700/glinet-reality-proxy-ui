#!/bin/sh /etc/rc.common

USE_PROCD=1
START=95
STOP=10

start_service() {
    grep -qx '4.11.3' /etc/glversion || return 0
    runtime=/var/run/glinet-reality
    [ ! -L "$runtime" ] || return 1
    (umask 077; mkdir -p "$runtime") && chmod 0700 "$runtime" || return 1
    procd_open_instance
    procd_set_param command /usr/libexec/glinet-reality/reality-subscriptions schedule --root /etc/glinet-reality --socket "$runtime/admin-panel.sock"
    procd_set_param respawn 3600 10 5
    procd_set_param term_timeout 30
    procd_close_instance
}
