import { isIP } from 'node:net';

const supported = new Set([
    'security', 'type', 'flow', 'sni', 'serverName', 'fp', 'fingerprint', 'pbk', 'publicKey',
    'sid', 'shortId', 'spx', 'spiderX', 'pqv', 'mldsa65Verify', 'encryption', 'headerType',
    'packetEncoding', 'packet-encoding', 'allowInsecure', 'insecure', 'support-x25519mlkem768', 'alpn',
]);
const knownUnsupported = new Set([
    'aid', 'auth', 'authority', 'allow-insecure', 'client-fingerprint', 'ech', 'extra', 'fm',
    'host', 'mode', 'mux', 'obfs', 'path', 'pcs', 'peer', 'ports', 'quicSecurity', 'serviceName',
    'skip-cert-verify', 'vcn',
]);

function unique(params, ...names) {
    const values = names.flatMap((name) => params.getAll(name));
    if (new Set(values).size > 1) throw new Error('conflicting-parameters');
    return values[0];
}

function hostIsValid(host) {
    return isIP(host) || (host.length <= 253 && host.includes('.') && host.split('.').every(
        (label) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(label),
    ));
}

function countryFromLabel(label) {
    if (/🇫🇮|\b(?:Finland|Helsinki|Tampere|Oulu|FI)\b/i.test(label)) return 'FI';
    if (/🇸🇪|\b(?:Sweden|Stockholm|Gothenburg|SE)\b/i.test(label)) return 'SE';
    return null;
}

export function parseRealityLink(link) {
    if (link.length > 4096 || /[\u0000-\u001f\u007f]/.test(link)) throw new Error('invalid-link');
    const url = new URL(link);
    const params = url.searchParams;
    if (url.protocol !== 'vless:' || unique(params, 'security')?.toLowerCase() !== 'reality') return null;
    const additional = [...params.keys()].find((key) => !supported.has(key));
    if (additional) throw new Error(knownUnsupported.has(additional) ? `parameter:${additional}` : 'additional-parameter');

    const transport = unique(params, 'type') ?? 'tcp';
    const flow = unique(params, 'flow') ?? '';
    const host = url.hostname.replace(/^\[|\]$/g, '');
    const serverName = unique(params, 'sni', 'serverName') || host;
    const fingerprint = unique(params, 'fp', 'fingerprint')?.toLowerCase() || 'chrome';
    const key = unique(params, 'pbk', 'publicKey') ?? '';
    const shortId = unique(params, 'sid', 'shortId') ?? '';
    const spiderX = unique(params, 'spx', 'spiderX');
    const postQuantumVerification = unique(params, 'pqv', 'mldsa65Verify');
    const postQuantumHandshake = unique(params, 'support-x25519mlkem768');
    const serverPort = Number(url.port);
    const id = decodeURIComponent(url.username);
    const encryption = unique(params, 'encryption') ?? 'none';
    const headerType = unique(params, 'headerType') ?? 'none';
    const packetEncoding = unique(params, 'packetEncoding', 'packet-encoding') ?? 'xudp';
    const insecure = unique(params, 'allowInsecure', 'insecure') ?? '';
    const alpn = unique(params, 'alpn');

    if (!['tcp', 'raw'].includes(transport) || !['', 'none'].includes(headerType) || !['', '/'].includes(url.pathname)) throw new Error('transport');
    if (!['', 'xtls-rprx-vision', 'xtls-rprx-vision-udp443'].includes(flow)) throw new Error('flow');
    if (!['', 'none'].includes(encryption)) throw new Error('encryption');
    if (!['', 'xudp'].includes(packetEncoding)) throw new Error('packet-encoding');
    if (!['', '0', 'false'].includes(insecure.toLowerCase())) throw new Error('insecure-verification');
    if (alpn) throw new Error('alpn');
    if (!hostIsValid(host) || !Number.isInteger(serverPort) || serverPort < 1 || serverPort > 65535) throw new Error('server-address');
    if (url.password || !/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id)) throw new Error('client-id');
    if (!hostIsValid(serverName)) throw new Error('server-name');
    if (!['chrome', 'firefox'].includes(fingerprint)) throw new Error('fingerprint');
    const publicKey = Buffer.from(key, 'base64url').toString('base64url');
    if (!/^[A-Za-z0-9+/_-]{43}=?$/.test(key) || key.replace(/=$/, '').replaceAll('+', '-').replaceAll('/', '_') !== publicKey) {
        throw new Error('public-key');
    }
    if (!/^(?:[0-9a-f]{2}){0,8}$/i.test(shortId)) throw new Error('short-id');
    if (spiderX && (!spiderX.startsWith('/') || spiderX.startsWith('//'))) throw new Error('spider-x');
    if (postQuantumVerification && !/^[A-Za-z0-9_-]{2603}$/.test(postQuantumVerification)) throw new Error('post-quantum-verification');
    if (postQuantumHandshake && postQuantumHandshake !== 'true') throw new Error('post-quantum-handshake');

    const label = decodeURIComponent(url.hash.slice(1));
    const country = countryFromLabel(label);
    return { host, serverPort, id, flow, serverName, fingerprint, publicKey, shortId, spiderX, country,
        ...(postQuantumVerification ? { postQuantumVerification } : {}),
        ...(postQuantumHandshake ? { postQuantumHandshake: true } : {}) };
}

export function decodeSubscription(payload, inspectProfile) {
    const content = payload.trim();
    let text = content;
    let format = 'uri-list';
    if (!/^[a-z0-9+.-]+:\/\//im.test(content)) {
        const base64 = content.replace(/\s+/g, '');
        if (!/^[A-Za-z0-9+/_-]+={0,2}$/.test(base64) || base64.length % 4 === 1) {
            throw new Error('Unknown subscription format.');
        }
        text = new TextDecoder('utf-8', { fatal: true }).decode(Buffer.from(base64, 'base64'));
        format = 'base64-uri-list';
    }

    const rows = text.split(/\r?\n/).map((row) => row.trim()).filter((row) => row && !row.startsWith('#'));
    if (!rows.length || rows.length > 2048 || rows.some((row) => !/^[a-z0-9+.-]+:\/\//i.test(row))) {
        throw new Error('Unknown subscription format.');
    }
    const profiles = [];
    const rejected = new Map();
    let unsupported = 0;
    for (const row of rows) {
        if (!/^vless:\/\//i.test(row)) continue;
        let profile;
        try {
            profile = parseRealityLink(row);
        } catch (error) {
            const reason = error instanceof URIError || error instanceof TypeError ? 'invalid-link' : error.message;
            rejected.set(reason, (rejected.get(reason) ?? 0) + 1);
            unsupported += 1;
        }
        if (profile) {
            profiles.push(profile);
            inspectProfile?.(row, profile);
        }
    }
    return { format, received: rows.length, profiles, unsupported, rejected: Object.fromEntries(rejected) };
}
