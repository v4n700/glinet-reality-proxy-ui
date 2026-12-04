import { Resolver } from 'node:dns/promises';
import { get } from 'node:https';
import { isIP } from 'node:net';

const [router, ...extra] = process.argv.slice(2);
if (isIP(router ?? '') !== 4 || extra.length) {
    process.stderr.write('Usage: node audit/preview-client.mjs <router-LAN-IPv4>\n');
    process.exit(2);
}

const hostname = 'www.youtube.com';
let systemAddress;
function httpsStatus(address, onLookup = () => {}) {
    return new Promise((resolve) => {
        let stage = address ? 'tcp' : 'dns';
        const request = get({
            hostname, family: 4, agent: false, signal: AbortSignal.timeout(6000),
            ...(address ? { lookup: (_name, _options, callback) => callback(null, address, 4) } : {}),
        }, (response) => {
            resolve({ http: response.statusCode });
            response.destroy();
        });
        request.on('socket', (socket) => {
            socket.once('lookup', (error, ip) => {
                if (error) return;
                stage = 'tcp';
                onLookup(ip);
            });
            socket.once('connect', () => { stage = 'tls'; });
            socket.once('secureConnect', () => { stage = 'http'; });
        });
        request.on('error', (error) => resolve({ stage, error: error.code ?? 'request-failed' }));
    });
}

// Test ordinary name resolution first. An explicit router query populates
// the active destination set, which can change the result of the next request.
const system = await httpsStatus(undefined, (address) => { systemAddress = address; });
const resolver = new Resolver({ timeout: 5000, tries: 1 });
resolver.setServers([router]);
let explicit;
try {
    const addresses = await resolver.resolve4(hostname);
    explicit = { answers: addresses.length };
    if (addresses.length) {
        // Keep the destination fixed when the router returns the original address.
        const sameAddress = systemAddress && addresses.includes(systemAddress);
        Object.assign(explicit, await httpsStatus(sameAddress ? systemAddress : addresses[0]));
        if (systemAddress) explicit.retriedSameAddress = sameAddress;
    }
} catch (error) {
    explicit = { dnsError: error.code ?? 'query-failed' };
}
console.log(JSON.stringify({ system, routerDNS: explicit }));
