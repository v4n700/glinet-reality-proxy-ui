#!/bin/sh

# Read-only diagnostics. Emit method availability and error classes only.
set -u
exec 2>/dev/null
app=/usr/libexec/glinet-reality/reality-subscriptions
rpc=/usr/lib/oui-httpd/rpc/glinet-reality
validator=/usr/share/gl-validator.d/glinet-reality.lua
root=/etc/glinet-reality
sock=/var/run/glinet-reality/admin-panel.sock
[ -S "$sock" ] || sock=/var/run/glinet-reality/panel.sock

printf 'GLINET_REALITY_PREVIEW_RPC_V1\n[package]\n'
opkg list-installed glinet-reality-plugin
if /etc/init.d/glinet-reality-subscriptions running; then printf 'service=running\n'; else printf 'service=stopped\n'; fi
for asset in "$app" "$rpc" "$validator"; do
    if [ -f "$asset" ]; then sha256sum "$asset"; else printf 'missing=%s\n' "$asset"; fi
done
if [ -S "$sock" ]; then printf 'socket=%s\n' "$(stat -c '%a:%u:%g' "$sock")"; else printf 'socket=missing\n'; fi
if [ -d "$root" ]; then printf 'state=%s\n' "$(stat -c '%a:%u:%g' "$root")"; else printf 'state=missing\n'; fi

printf '[requests]\n'
for method in tunnel_plan list; do
    reply=$(printf '{"action":"%s"}\n' "$method" | timeout 4 "$app" oui --root "$root") || reply='{}'
    error=$(printf '%s\n' "$reply" | jsonfilter -e '@.error')
    case "$error" in ''|*[!a-z0-9-]*) error=none ;; esac
    case "$reply" in *\"plan\":*) shape=plan ;; '{}'|*\"entries\":*) shape=list ;; *) shape=other ;; esac
    printf 'cli-%s=%s:%s\n' "$method" "$shape" "$error"
done

timeout 5 lua - "$sock" "$rpc" "$validator" <<'LUA'
local ok, json = pcall(require, "cjson.safe")
if not ok then print("lua-json=missing"); return end
for _, item in ipairs({{"rpc", arg[2]}, {"validator", arg[3]}}) do
    local loaded, methods = pcall(dofile, item[2])
    local available = loaded and type(methods) == "table" and methods.tunnel_plan
    print(item[1] .. "-method=" .. (available and type(available) or "missing"))
end
local loaded, unix = pcall(require, "socket.unix")
if not loaded then print("unix-connect=transport-unavailable"); return end
local socket = type(unix) == "function" and unix() or unix.stream()
if socket then socket:settimeout(2) end
if not socket or not socket:connect(arg[1]) then print("unix-connect=failed"); return end
socket:send('{"action":"tunnel_plan"}\n')
local raw = socket:receive("*l")
socket:close()
local reply = raw and json.decode(raw)
if type(reply) ~= "table" then print("unix-reply=invalid"); return end
print("unix-reply=" .. (reply.plan and "plan" or "missing-plan"))
print("unix-run=" .. (reply.run and "present" or "missing"))
if type(reply.error) == "string" and reply.error:match("^[a-z0-9-]+$") then print("unix-error=" .. reply.error) end
LUA

printf '[log_classes]\n'
logread | awk '
    /glinet.reality|tunnel_plan/ {
        line=tolower($0)
        if (line ~ /permission denied/) seen["permission-denied"]=1
        if (line ~ /not found|no such file|not registered|unknown method/) seen["not-found"]=1
        if (line ~ /attempt to|stack traceback|syntax error/) seen["lua-error"]=1
        if (line ~ /validate|invalid parameter/) seen["validation-error"]=1
        if (line ~ /connection refused|connect\(\).*failed/) seen["connect-failed"]=1
    }
    END { for (label in seen) print label }
'
printf 'GLINET_REALITY_PREVIEW_RPC_END\n'
