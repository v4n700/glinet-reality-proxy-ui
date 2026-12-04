import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import fengari from 'fengari';

const { lua, lauxlib, lualib, to_luastring, to_jsstring } = fengari;
const upstream = new URL('../../out/upstream/passwall2/luci-app-passwall2/', import.meta.url);
const files = {
    'luasrc/passwall2/util_xray.lua': '7eeb984f0728cd4b5fa15aef7026727bf1036209c4348af795e74c131d68f9fd',
    'luasrc/passwall2/api.lua': '4490225f2e7cb469bb3daf870a3ef94b6825ad50d0e5f67cc258454a98bff871',
    'root/usr/share/passwall2/subscribe.lua': '3badb3038f33c0b3d43a95bdb0240a8469942ea05b5d6e39aff9168ba467b8e8',
};
const compatibility = `
    arg = {}
    package = { seeall = function() end }
    module = function(name) assert(name == 'luci.passwall2.util_xray') end
    require = function(name)
        assert(name == 'luci.passwall2.api')
        return {
            get_app_version = function(app) assert(app == 'xray'); return '26.11.9' end,
            datatypes = { hostname = function() return false end },
            cleanEmptyTables = function(value) return next(value) and value or nil end,
        }
    end
    dofile, loadfile, load = nil, nil, nil
`;

function verifiedSource(path) {
    const source = readFileSync(new URL(path, upstream), 'utf8').replace(/\r\n/g, '\n');
    if (createHash('sha256').update(source).digest('hex') !== files[path]) {
        throw new Error('PassWall2 source differs from the audited version');
    }
    return source;
}

function initialize() {
    const state = lauxlib.luaL_newstate();
    try {
        for (const [name, library] of [['_G', lualib.luaopen_base], ['string', lualib.luaopen_string], ['table', lualib.luaopen_table]]) {
            lauxlib.luaL_requiref(state, to_luastring(name), library, 1);
            lua.lua_pop(state, 1);
        }
        run(state, compatibility, 'initialization');
        return state;
    } catch (error) {
        lua.lua_close(state);
        throw error;
    }
}

function section(source, from, to) {
    const first = source.indexOf(`\n${from}`);
    const last = source.indexOf(`\n${to}`, first + 1);
    if (first < 0 || last <= first) throw new Error('PassWall2 module boundary was not found');
    return source.slice(first, last);
}

function run(state, source, label) {
    if (lauxlib.luaL_loadstring(state, to_luastring(source)) !== lua.LUA_OK ||
        lua.lua_pcall(state, 0, 0, 0) !== lua.LUA_OK) {
        throw new Error(`PassWall2 Lua ${label}: ${lua.lua_tojsstring(state, -1)}`);
    }
}

function readTable(state, index) {
    const table = lua.lua_absindex(state, index);
    const output = Object.create(null);
    lua.lua_pushnil(state);
    while (lua.lua_next(state, table)) {
        if (lua.lua_type(state, -2) !== lua.LUA_TSTRING) throw new Error('Unexpected non-string key in PassWall2 outbound');
        const key = to_jsstring(lua.lua_tolstring(state, -2));
        switch (lua.lua_type(state, -1)) {
            case lua.LUA_TSTRING: output[key] = lua.lua_tojsstring(state, -1); break;
            case lua.LUA_TNUMBER: output[key] = lua.lua_tonumber(state, -1); break;
            case lua.LUA_TBOOLEAN: output[key] = lua.lua_toboolean(state, -1); break;
            case lua.LUA_TTABLE: output[key] = readTable(state, -1); break;
            default: throw new Error('Unexpected value in PassWall2 outbound');
        }
        lua.lua_pop(state, 1);
    }
    return output;
}

export function passwall2Outbound(profile) {
    const source = verifiedSource('luasrc/passwall2/util_xray.lua');
    const values = {
        '.name': 'flint2-lab', type: 'Xray', protocol: 'vless', transport: 'raw', tls: '1', reality: '1',
        address: profile.host, port: String(profile.serverPort), uuid: profile.id, flow: profile.flow,
        tls_serverName: profile.serverName, fingerprint: profile.fingerprint,
        reality_publicKey: profile.publicKey, reality_shortId: profile.shortId, reality_spiderX: profile.spiderX,
        use_mldsa65Verify: profile.postQuantumVerification ? '1' : '0', reality_mldsa65Verify: profile.postQuantumVerification,
    };
    const state = initialize();
    try {
        run(state, source, 'load');
        lua.lua_getglobal(state, to_luastring('gen_outbound'));
        lua.lua_pushliteral(state, 'lab');
        lua.lua_newtable(state);
        for (const [key, value] of Object.entries(values)) {
            if (value === undefined) continue;
            lua.lua_pushstring(state, to_luastring(value));
            lua.lua_setfield(state, -2, to_luastring(key));
        }
        lua.lua_pushliteral(state, 'reality');
        if (lua.lua_pcall(state, 3, 1, 0) !== lua.LUA_OK || lua.lua_type(state, -1) !== lua.LUA_TTABLE) {
            throw new Error('PassWall2 gen_outbound did not return a VLESS configuration');
        }
        const result = readTable(state, -1);
        delete result._id;
        delete result._flag;
        delete result._flag_proxy_tag;
        delete result.streamSettings.sockopt.mark;
        return result;
    } finally {
        lua.lua_close(state);
    }
}

// Invoke only the subscription parser's VLESS branch, outside its CLI and UCI entry points.
export function comparePasswall2Import(link, profile) {
    const api = verifiedSource('luasrc/passwall2/api.lua');
    const subscription = verifiedSource('root/usr/share/passwall2/subscribe.lua');
    const source = [
        section(api, 'function UrlDecode(', '-- Calculate the MD5 hash of a file.'),
        section(api, 'function trim(', 'function is_exist('),
        'local api = { trim = trim }; local DEFAULT_VLESS_TYPE = "xray"; local has_xray = true; local DEFAULT_ALLOWINSECURE = false',
        section(subscription, 'local function parse_host_port(', 'local function curl('),
        'function import_vless(value) return processData("vless", value, "2", "lab") end',
    ].join('\n');
    const state = initialize();
    try {
        run(state, source, 'import load');
        lua.lua_getglobal(state, to_luastring('import_vless'));
        lua.lua_pushstring(state, to_luastring(link.slice('vless://'.length)));
        if (lua.lua_pcall(state, 1, 1, 0) !== lua.LUA_OK || lua.lua_type(state, -1) !== lua.LUA_TTABLE) return 'unavailable';
        const node = readTable(state, -1);
        const equivalent = node.type === 'Xray' && node.transport === 'raw' && node.reality === '1' &&
            node.tls_allowInsecure === '0' && node.uuid === profile.id && node.address === profile.host &&
            Number(node.port) === profile.serverPort && (node.flow ?? '') === profile.flow &&
            (node.tls_serverName || node.address) === profile.serverName &&
            (node.fingerprint || 'chrome') === profile.fingerprint && node.reality_publicKey === profile.publicKey &&
            (node.reality_shortId ?? '') === profile.shortId && (node.reality_spiderX ?? '') === (profile.spiderX ?? '') &&
            (node.reality_mldsa65Verify ?? '') === (profile.postQuantumVerification ?? '');
        return equivalent ? 'equivalent' : 'different';
    } finally {
        lua.lua_close(state);
    }
}
