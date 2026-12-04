package main

import (
	"os"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

func TestOUIBrokerUsesFirmwareCosocket(t *testing.T) {
	broker, err := os.ReadFile("../oui/rpc.lua")
	if err != nil {
		t.Fatal(err)
	}
	validator, err := os.ReadFile("../oui/validator.lua")
	if err != nil {
		t.Fatal(err)
	}
	state := lua.NewState()
	defer state.Close()
	script := `
local version, payload, opened, closed, readFails = "4.11.3", nil, 0, 0, false
io.open = function(path, mode)
    assert(path == "/etc/glversion" and mode == "r")
    return {
        read = function(self, pattern) assert(pattern == "*l"); return version end,
        close = function() end,
    }
end
require = function(name)
    assert(name == "cjson.safe")
    return {
        encode = function(value) payload = value; return "encoded request" end,
        decode = function(value) assert(value == "encoded reply"); return { entries = {} } end,
    }
end
local socket = {
    settimeout = function(self, ms) assert(ms == 1000 or ms == 15000) end,
    connect = function(self, endpoint) assert(endpoint == "unix:/var/run/glinet-reality/panel.sock"); return true end,
    send = function(self, data) assert(data == "encoded request\n"); return #data end,
    receive = function(self, pattern)
        assert(pattern == "*l")
        if not readFails then return "encoded reply" end
    end,
    close = function() closed = closed + 1 end,
}
ngx = { socket = { tcp = function() opened = opened + 1; return socket end } }
local methods = (function() ` + string(broker) + ` end)()
local valid = (function() ` + string(validator) + ` end)()
for method in pairs(methods) do assert(valid[method] == true) end
for method in pairs(valid) do assert(type(methods[method]) == "function") end
local source = "https://subscriptions.example/fixture?a=1&b=2"
assert(methods.configure({ source = source, action = "wrong", countries = {}, priority = {"FI"}, exclude = {} }).entries)
assert(payload.source == source and payload.action == "configure")
assert(payload.countries == nil and payload.priority[1] == "FI" and payload.exclude == nil)
assert(methods.configure(false).error == "invalid-settings" and opened == 1 and closed == 1)
version = "4.12.0"
assert(methods.list({}).error == "unsupported-firmware" and opened == 1)
version, readFails = "4.11.3", true
assert(methods.list({}).error == "operation-failed" and closed == 2)
`
	if err := state.DoString(script); err != nil {
		t.Fatal(err)
	}
}
