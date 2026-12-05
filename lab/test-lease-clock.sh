#!/bin/sh
# Exercise watchdog transitions with a simulated monotonic clock and no routing changes.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
work=$(mktemp -d "$root/out/lease-clock.XXXXXX")
case "$work" in "$root"/out/lease-clock.??????) ;; *) exit 1 ;; esac
trap 'rm -rf -- "$work"' EXIT

. "$root/lab/flint-lease-clock.sh"

# The simulation runs serially. The router uses the real flock in locked().
locked() { "$@"; }
now() { printf '%s\n' "$time"; }
revert() {
    printf '%s\n' "$time" >> "$lease/reverted-at"
    set_state reverted
}

sleep() {
    time=$((time + "$1"))
    if [ "$time" -eq 1 ]; then set_state active; fi
    case "$scenario" in
        renewed)
            if [ "$time" -le 240 ] && [ "$((time % 20))" -eq 0 ]; then
                renew
            fi ;;
        stopped)
            if [ "$time" -eq 40 ]; then revert; fi ;;
    esac
}

lifetime=120
for scenario in fixed renewed stopped; do
    lease=$work/$scenario
    mkdir "$lease"
    time=0
    watch
    test "$(state)" = reverted
    case "$scenario" in
        fixed) test "$(cat "$lease/reverted-at")" = 120 ;;
        renewed) test "$(cat "$lease/reverted-at")" = 360 ;;
        stopped) test "$(cat "$lease/reverted-at")" = 40 ;;
    esac
done

lease=$work/expired
mkdir "$lease"
time=0
arm
if renew; then exit 1; fi
set_state active
time=120
if renew; then exit 1; fi
test "$(cat "$lease/deadline")" = 120
printf 'PASS fixed rollback, renewable lease, manual stop and rejection of expired renewal\n'
