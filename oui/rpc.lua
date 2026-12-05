local json = require "cjson.safe"
local rpc = require "oui.rpc"

local endpoint = "unix:/var/run/glinet-reality/admin-panel.sock"

local function administrator_request()
    if not ngx.ctx or type(ngx.ctx.sid) ~= "string" or ngx.ctx.sid == "" then
        return false
    end
    local site = ngx.var.http_sec_fetch_site
    local origin = ngx.var.http_origin
    if site and site ~= "same-origin" then
        return false
    end
    if origin then
        local scheme, host = ngx.var.scheme, ngx.var.http_host
        if not host or (scheme ~= "http" and scheme ~= "https") then
            return false
        end
        local default_port = scheme == "https" and ":443$" or ":80$"
        local expected = scheme .. "://" .. host:lower():gsub(default_port, "")
        if origin:lower():gsub(default_port, "") ~= expected then
            return false
        end
    end
    -- OUI's ubus session lookup yields on the firmware's Lua 5.1 runtime.
    local session = rpc.session()
    return type(session) == "table" and session.aclgroup == "root"
end

local function invoke(action, args)
    if type(args) ~= "table" then
        return { error = "invalid-settings" }
    end
    if not administrator_request() then
        return { error = "permission-denied" }
    end
    local firmware = io.open("/etc/glversion", "r")
    if not firmware then
        return { error = "unsupported-firmware" }
    end
    local version = firmware:read("*l")
    firmware:close()
    if version ~= "4.11.3" then
        return { error = "unsupported-firmware" }
    end
    local request = {}
    for key, value in pairs(args) do
        request[key] = value
    end
    if action == "configure" then
        -- The firmware decoder turns an empty JSON array into a plain Lua table.
        for _, key in ipairs({ "countries", "priority", "exclude" }) do
            if type(request[key]) == "table" and next(request[key]) == nil then
                request[key] = nil
            end
        end
    end
    request.action = action
    local input = json.encode(request)
    if not input or #input > 16384 then
        return { error = "invalid-settings" }
    end

    local socket = ngx.socket.tcp()
    socket:settimeout(1000)
    if not socket:connect(endpoint) or not socket:send(input .. "\n") then
        socket:close()
        return { error = "operation-failed" }
    end
    socket:settimeout(15000)
    local output = socket:receive("*l")
    socket:close()
    if not output then
        return { error = "operation-failed" }
    end
    local reply = json.decode(output)
    if type(reply) ~= "table" then
        return { error = "operation-failed" }
    end
    return reply
end

return {
    list = function(args) return invoke("list", args) end,
    profiles = function(args) return invoke("profiles", args) end,
    configure = function(args) return invoke("configure", args) end,
    refresh = function(args) return invoke("refresh", args) end,
    set_enabled = function(args) return invoke("set_enabled", args) end,
    rollback = function(args) return invoke("rollback", args) end,
    remove = function(args) return invoke("remove", args) end,
    tunnel_plan = function(args) return invoke("tunnel_plan", args) end,
    tunnel_status = function(args) return invoke("tunnel_status", args) end,
    tunnel_options = function(args) return invoke("tunnel_options", args) end,
    set_kill_switch = function(args) return invoke("set_kill_switch", args) end,
    start_tunnel = function(args) return invoke("start_tunnel", args) end,
    stop_tunnel = function(args) return invoke("stop_tunnel", args) end,
    save_tunnel_plan = function(args) return invoke("save_tunnel_plan", args) end,
    check_tunnel = function(args) return invoke("check_tunnel", args) end,
    check_destination_url = function(args) return invoke("check_destination_url", args) end,
}
