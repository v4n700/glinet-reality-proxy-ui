import { passwall2Outbound } from './passwall2/xray-outbound.mjs';

export function tvXrayConfig(profile, network) {
    const flow = network.quicProbePort && profile.flow === 'xtls-rprx-vision'
        ? 'xtls-rprx-vision-udp443' : profile.flow;
    const outbound = passwall2Outbound({ ...profile, flow });
    outbound.tag = 'tv-reality';
    if (network.wan) {
        outbound.streamSettings.sockopt = {
            ...outbound.streamSettings.sockopt,
            interface: network.wan,
        };
    }
    const config = {
        log: { access: 'none', loglevel: 'warning' },
        inbounds: [
            {
                tag: 'tv-device', listen: '127.0.0.1', port: network.proxyPort, protocol: 'tunnel',
                settings: { allowedNetwork: 'tcp,udp', followRedirect: true },
                streamSettings: { sockopt: { tproxy: 'tproxy' } },
            },
            ...(!network.doh ? [{
                tag: 'tv-dns', listen: '0.0.0.0', port: network.dnsPort, protocol: 'tunnel',
                settings: { allowedNetwork: 'tcp,udp', rewriteAddress: network.resolver, rewritePort: 53 },
            }] : []),
        ],
        outbounds: [outbound],
    };
    if (network.quicProbePort) {
        config.inbounds.push({
            listen: '127.0.0.1', port: network.quicProbePort, protocol: 'tunnel',
            settings: { allowedNetwork: 'udp', rewriteAddress: '1.1.1.1', rewritePort: 443 },
        });
    }
    if (network.statsPort) {
        config.stats = {};
        config.api = {
            tag: 'tv-stats', listen: `127.0.0.1:${network.statsPort}`, services: ['StatsService'],
        };
        config.policy = { system: { statsInboundDownlink: true, statsOutboundDownlink: true, statsOutboundUplink: true } };
        config.inbounds[0].sniffing = { enabled: true, destOverride: ['tls', 'quic'], routeOnly: true };
        config.outbounds.push({ ...outbound, tag: 'tv-media' });
        config.routing = { domainStrategy: 'AsIs', rules: [
            { type: 'field', inboundTag: ['tv-device'], domain: ['domain:googlevideo.com'], outboundTag: 'tv-media' },
        ] };
    }
    return config;
}
