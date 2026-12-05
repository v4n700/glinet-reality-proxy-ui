#!/bin/sh /etc/rc.common

START=18

start() {
    grep -qx '4.11.3' /etc/glversion || return 0
    /etc/init.d/glinet-reality-subscriptions enabled || return 0
    /usr/libexec/glinet-reality/reality-subscriptions restore-protection
}
