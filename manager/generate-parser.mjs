import { createHash } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';

const upstream = new URL('../out/upstream/passwall2/luci-app-passwall2/', import.meta.url);
const pins = {
    'luasrc/passwall2/api.lua': '4490225f2e7cb469bb3daf870a3ef94b6825ad50d0e5f67cc258454a98bff871',
    'luasrc/passwall2/util_xray.lua': '7eeb984f0728cd4b5fa15aef7026727bf1036209c4348af795e74c131d68f9fd',
    'root/usr/share/passwall2/subscribe.lua': '3badb3038f33c0b3d43a95bdb0240a8469942ea05b5d6e39aff9168ba467b8e8',
};

function verified(path) {
    const source = readFileSync(new URL(path, upstream), 'utf8').replace(/\r\n/g, '\n');
    if (createHash('sha256').update(source).digest('hex') !== pins[path]) throw new Error('PassWall2 source does not match the audited commit');
    return source;
}

function section(source, from, to) {
    const first = source.indexOf(`\n${from}`);
    const last = source.indexOf(`\n${to}`, first + 1);
    if (first < 0 || last <= first) throw new Error('Unexpected PassWall2 source boundary');
    return source.slice(first + 1, last).trimEnd();
}

const api = verified('luasrc/passwall2/api.lua');
const subscription = verified('root/usr/share/passwall2/subscribe.lua');
const branch = section(subscription, '\telseif szType == "vless" then', '\telseif szType == \'hysteria\' then');
const start = branch.indexOf('\t\tresult.protocol = "vless"');
if (start < 0) throw new Error('Unexpected PassWall2 VLESS branch');

const source = [
    '-- SPDX-License-Identifier: GPL-3.0-only',
    '-- PassWall2 26.12.1-1, 73964c0cc6e7adddfa96a728515c5a7eb936dd0c.',
    '-- Authors: xiaorouji, Openwrt-Passwall Organization and contributors.',
    '-- Extracted from api.lua and subscribe.lua by generate-parser.mjs.',
    '-- Local adapter restricts input to native Xray VLESS / REALITY over RAW TCP.',
    section(api, 'function UrlDecode(', '-- Calculate the MD5 hash of a file.'),
    section(api, 'function trim(', 'function is_exist('),
    'local api = { trim = trim }',
    section(subscription, 'local function parse_host_port(', '-- Processing data'),
    'function import_vless(content)',
    '\tlocal result = { type = "Xray" }',
    '\tlocal sub_allowinsecure = false',
    branch.slice(start).split('\n').map((line) => line.replace(/^\t/, '')).join('\n'),
    '\treturn result',
    'end',
    '',
].join('\n');
writeFileSync(new URL('./passwall2-vless.lua', import.meta.url), source);

const xray = verified('luasrc/passwall2/util_xray.lua');
const outbound = [
    '-- SPDX-License-Identifier: GPL-3.0-only',
    '-- PassWall2 26.12.1-1, 73964c0cc6e7adddfa96a728515c5a7eb936dd0c.',
    '-- Authors: xiaorouji, Openwrt-Passwall Organization and contributors.',
    '-- The caller supplies only RAW TCP VLESS + REALITY parameters.',
    'local api = {',
    '    datatypes = { hostname = function() return false end },',
    '    cleanEmptyTables = function(value) return next(value) and value or nil end,',
    '}',
    section(xray, 'function gen_outbound(', 'function gen_config_server('),
    '',
].join('\n');
writeFileSync(new URL('./passwall2-xray.lua', import.meta.url), outbound);
