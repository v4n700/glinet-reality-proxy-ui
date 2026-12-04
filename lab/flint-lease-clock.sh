# Read the monotonic boot clock so time corrections cannot extend the trial.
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

arm() {
    [ -z "$(state)" ] || return 1
    printf '%s\n' "$(( $(now) + lifetime ))" > "$lease/deadline" && set_state armed
}

watch() {
    locked arm || return 1
    deadline=$(cat "$lease/deadline")
    while [ "$(now)" -lt "$deadline" ] && [ "$(state)" != reverted ]; do
        sleep 1
    done
    [ "$(state)" != reverted ] || return 0
    while ! locked revert; do sleep 1; done
}
