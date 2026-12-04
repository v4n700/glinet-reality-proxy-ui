export const loopback = '127.0.0.1';

export function supportsProfile(core, profile) {
    return core === 'xray' || (core === 'sing-box' && !profile.postQuantumVerification && profile.flow !== 'xtls-rprx-vision-udp443');
}

export function socksConfig(core, port, profile) {
    const { host, serverPort, id, flow, serverName, fingerprint, publicKey, shortId, spiderX, postQuantumVerification } = profile;
    if (core === 'xray') {
        return {
            log: { access: 'none', error: 'none', loglevel: 'none' },
            inbounds: [{ listen: loopback, port, protocol: 'socks', settings: { udp: true } }],
            outbounds: [{
                protocol: 'vless',
                settings: { address: host, port: serverPort, id, encryption: 'none', flow },
                streamSettings: {
                    network: 'raw', security: 'reality',
                    realitySettings: { serverName, fingerprint, password: publicKey, shortId, spiderX, mldsa65Verify: postQuantumVerification },
                },
            }],
        };
    }
    if (core !== 'sing-box') throw new Error('Unsupported VPN core.');
    return {
        log: { disabled: true },
        inbounds: [{ type: 'socks', listen: loopback, listen_port: port }],
        outbounds: [{
            type: 'vless', server: host, server_port: serverPort, uuid: id, flow,
            tls: { enabled: true, server_name: serverName, utls: { enabled: true, fingerprint },
                reality: { enabled: true, public_key: publicKey, short_id: shortId } },
        }],
    };
}
