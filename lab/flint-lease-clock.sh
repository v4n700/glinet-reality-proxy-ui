# Read the monotonic boot clock so time corrections cannot extend the lease.
now() {
    read -r uptime _ < /proc/uptime
    printf '%s\n' "${uptime%%.*}"
}

state() {
    if [ -f "$lease/state" ]; then cat "$lease/state"; fi
}

set_state() {
    printf '%s\n' "$1" > "$lease/state.next" && mv -f "$lease/state.next" "$lease/state"
}

locked() (
    flock -x 9 || exit 1
    "$@"
) 9>"$lease/lock"

before_deadline() {
    local deadline
    read -r deadline < "$lease/deadline" || return 1
    [ "$(now)" -lt "$deadline" ]
}

extend_deadline() {
    printf '%s\n' "$(( $(now) + lifetime ))" > "$lease/deadline.next" &&
        mv -f "$lease/deadline.next" "$lease/deadline"
}

arm() {
    [ -z "$(state)" ] && extend_deadline && set_state armed
}

renew() {
    [ "$(state)" = active ] && before_deadline && extend_deadline
}

revert_expired() {
    [ "$(state)" != reverted ] || return 0
    if before_deadline; then return 1; fi
    revert
}

watch() {
    locked arm || return 1
    while [ "$(state)" != reverted ]; do
        if ! before_deadline && locked revert_expired; then return 0; fi
        sleep 1
    done
}
