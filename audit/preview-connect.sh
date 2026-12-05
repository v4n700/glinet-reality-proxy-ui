#!/bin/sh

# Check saved profiles through a temporary loopback SOCKS port. Do not start
# the packaged tunnel, change routing or print the saved plan or credentials.
set -u
exec 2>/dev/null
dir=/usr/libexec/glinet-reality
app=$dir/reality-subscriptions
root=/etc/glinet-reality
runtime=/var/run/glinet-reality
target=${1:-status}

printf 'GLINET_REALITY_PREVIEW_CONNECT_V1\n[runtime]\n'
opkg list-installed glinet-reality-plugin
if [ -e "$runtime/active-lease" ]; then printf 'active-lease=present\n'; else printf 'active-lease=absent\n'; fi
preflight=$(timeout 8 sh "$dir/preflight.sh" --explain)
case "$preflight" in
    compatible|stock-vpn-active*|stock-vpn-unknown*|tunnel-network-unsupported*) printf 'preflight=%s\n' "$preflight" ;;
    *) printf 'preflight=unavailable\n' ;;
esac

socket=$runtime/admin-panel.sock
[ -S "$socket" ] || socket=$runtime/panel.sock
timeout 5 lua - "$socket" <<'LUA'
local json = require("cjson.safe")
local unix = require("socket.unix")
local socket = type(unix) == "function" and unix() or unix.stream()
socket:settimeout(2)
if not socket:connect(arg[1]) then print("run=socket-unavailable"); return end
socket:send('{"action":"tunnel_plan"}\n')
local raw = socket:receive("*l")
socket:close()
local reply = raw and json.decode(raw)
local run = type(reply) == "table" and reply.run
if type(run) ~= "table" then print("run=unavailable"); return end
for _, key in ipairs({"state", "error"}) do
    local value = run[key]
    if type(value) == "string" and value:match("^[a-z0-9-]+$") then print("run-" .. key .. "=" .. value) end
end
LUA

report() {
    lua -e '
local json = require("cjson.safe")
local result = json.decode(io.read("*a"))
if type(result) ~= "table" then print("result=unavailable"); return end
local function label(value)
    return type(value) == "string" and value:match("^[a-z0-9-]+$") and value or "-"
end
print("result=" .. label(result.state) .. " error=" .. label(result.error))
local tunnel = result.tunnel
if type(tunnel) ~= "table" then return end
for _, key in ipairs({"profiles", "selected", "domains", "ipv4", "ipv6"}) do
    if type(tunnel[key]) == "number" then print(key .. "=" .. tunnel[key]) end
end
for _, attempt in ipairs(tunnel.attempts or {}) do
    if type(attempt.priority) == "number" then
        local status = type(attempt.httpsStatus) == "number" and attempt.httpsStatus or 0
        print("priority=" .. attempt.priority .. " state=" .. label(attempt.state) .. " error=" .. label(attempt.error) .. " http=" .. status)
    end
end'
}

printf '[config]\n'
timeout 13 "$app" check-tunnel --root "$root" | report
printf '[https]\n'
wan=$(ubus -t 4 call network.interface.wan status | jsonfilter -e '@.l3_device')
case "$wan" in
    ''|-*|*[!a-zA-Z0-9_.-]*) printf 'result=wan-unavailable\n' ;;
    *) timeout 65 "$app" probe-tunnel --root "$root" --target "$target" --outbound-interface "$wan" | report ;;
esac
printf 'GLINET_REALITY_PREVIEW_CONNECT_END\n'
