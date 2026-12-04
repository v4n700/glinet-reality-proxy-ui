import { spawnSync } from 'node:child_process';
import { createHash, generateKeyPairSync, randomBytes, randomUUID } from 'node:crypto';
import { mkdtempSync, readFileSync, rmdirSync, rmSync, writeFileSync } from 'node:fs';
import { isIP } from 'node:net';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { passwall2Outbound } from './passwall2/xray-outbound.mjs';
import { readLabScript, runFlintSSH, tarEntry } from './probe-flint.mjs';
import { tvXrayConfig } from './flint-tv-xray.mjs';

const host = process.argv[2];
const splitFixture = process.argv[3] === '--split-fixture';
const panelRuntime = process.argv[3] === '--panel-runtime';
const selectedClient = splitFixture || panelRuntime ? undefined : process.argv[3];
const validateOnly = host === '--check-configs';
const validatePlanOnly = host === '--check-plan';
if (!validateOnly && !validatePlanOnly && (!isIP(host ?? '') || !process.stdin.isTTY ||
    (selectedClient !== undefined && (isIP(selectedClient) !== 4 || selectedClient === host)))) {
    process.stderr.write('Run in an interactive terminal: node lab/test-flint-policy.mjs <router-IP> [read-only-client-IPv4 | --split-fixture | --panel-runtime]\n');
    process.exit(2);
}

const out = new URL('../out/', import.meta.url);
const target4 = '198.51.100.2';
const target6 = '2001:db8:61:2::2';
const fixtureMAC = '02:00:00:00:00:02';
const absentMAC = '02:00:00:00:00:03';
const fixturePorts = '53,443,18080,18081';
const realityPort = 24443;
const name = 'reality-policy.invalid';
const flow = 'xtls-rprx-vision';
const id = randomUUID();
const shortId = randomBytes(4).toString('hex');
const keys = generateKeyPairSync('x25519');
const server = {
    log: { loglevel: 'warning' },
    inbounds: [{
        listen: target4, port: realityPort, protocol: 'vless',
        settings: { clients: [{ id, flow }], decryption: 'none' },
        streamSettings: { network: 'raw', security: 'reality', realitySettings: {
            target: '198.51.100.3:18443', serverNames: [name],
            privateKey: keys.privateKey.export({ format: 'jwk' }).d, shortIds: [shortId],
        } },
    }],
    outbounds: [
        { protocol: 'blackhole', tag: 'reject' },
        ...[
            [target4, '198.51.100.3', 'origin4'],
            [target6, '2001:db8:61:2::3', 'origin6'],
        ].map(([address, directAddress, tag]) => ({
            protocol: 'freedom', sendThrough: address, tag,
            settings: {
                finalRules: [{ action: 'allow', network: 'tcp,udp', ip: [address, directAddress], port: fixturePorts }],
            },
        })),
    ],
    routing: { rules: [
        { type: 'field', ip: [target4, '198.51.100.3'], port: fixturePorts, outboundTag: 'origin4' },
        { type: 'field', ip: [target6, '2001:db8:61:2::3'], port: fixturePorts, outboundTag: 'origin6' },
    ] },
};

const fixtureProfile = (clientFlow) => ({
    host: target4, serverPort: realityPort, id, flow: clientFlow, serverName: name,
    fingerprint: 'chrome', publicKey: keys.publicKey.export({ format: 'jwk' }).x, shortId,
});
const clientConfig = (clientFlow) => ({
    log: { loglevel: 'warning' },
    inbounds: [['0.0.0.0', 15444], ['::', 15445]].map(([listen, port]) => ({
        listen, port, protocol: 'tunnel',
        settings: { allowedNetwork: 'tcp,udp', followRedirect: true },
        streamSettings: { sockopt: { tproxy: 'tproxy' } },
    })),
    outbounds: [passwall2Outbound(fixtureProfile(clientFlow))],
});
const client = clientConfig(flow);
const leaseClient = {
    ...client,
    inbounds: [{ ...client.inbounds[0], listen: '127.0.0.1' }, {
        listen: '127.0.0.1', port: 15445, protocol: 'tunnel',
        settings: { allowedNetwork: 'tcp,udp', rewriteAddress: target4, rewritePort: 53 },
    }],
};
const quicClient = clientConfig('xtls-rprx-vision-udp443');
const tvClient = tvXrayConfig(fixtureProfile(flow), {
    proxyPort: 15446, dnsPort: 15447, resolver: target4, wan: 'uplink',
});

if (validateOnly) {
    const binary = fileURLToPath(new URL('cores/xray.exe', out));
    const tvNetwork = { proxyPort: 15446, dnsPort: 15447, quicProbePort: 15448, statsPort: 15449, resolver: '1.1.1.1', wan: 'uplink' };
    const tvRaw = tvXrayConfig(fixtureProfile(flow), tvNetwork);
    const tvDoH = tvXrayConfig(fixtureProfile(flow), { ...tvNetwork, doh: true });
    for (const [label, config] of Object.entries({ client, quicClient, server, tvClient, tvRaw, tvDoH })) {
        const check = spawnSync(binary, ['run', '-test', '-c', 'stdin:'], {
            input: JSON.stringify(config), encoding: 'utf8', windowsHide: true, timeout: 8000,
        });
        if (check.status !== 0) {
            process.stderr.write(`Rejected ${label} configuration\n${check.stdout ?? ''}${check.stderr ?? ''}`);
            process.exit(1);
        }
        console.log(`Validated ${label} configuration\n`);
    }
    process.exit(0);
}

function compileFixturePlans() {
    const system = { win32: 'windows', linux: 'linux', darwin: 'darwin' }[process.platform];
    const arch = { x64: 'amd64', arm64: 'arm64' }[process.arch];
    const extension = process.platform === 'win32' ? '.exe' : '';
    const manager = fileURLToPath(new URL(`manager/reality-subscriptions-${system}-${arch}${extension}`, out));
    const root = mkdtempSync(fileURLToPath(new URL('policy-plan-', out)));
    const planFile = join(root, 'tunnel-plan.json');
    const files = [];
    try {
        const lists = [
            { name: 'Domains', enabled: true, destinations: 'Selected.Policy.Invalid.\nselected.policy.invalid # duplicate' +
                (panelRuntime ? '\nprivate.policy.invalid' : '') },
            { name: 'Addresses', enabled: true, destinations: '198.51.100.5\n2001:db8:61:2::5\n198.51.100.5/32' },
            { name: 'Disabled', enabled: false, destinations: 'direct.policy.invalid\n198.51.100.3\n2001:db8:61:2::3' },
        ];
        const cases = [
            { mode: 'all', devices: [], suffix: 'all' },
            { mode: 'include', devices: [fixtureMAC, absentMAC], suffix: 'include-selected' },
            { mode: 'include', devices: [absentMAC], suffix: 'include-other' },
            { mode: 'exclude', devices: [absentMAC, fixtureMAC], suffix: 'exclude-selected' },
            { mode: 'exclude', devices: [absentMAC], suffix: 'exclude-other' },
        ];
        for (const [index, { mode, devices, suffix }] of cases.entries()) {
            const plan = {
                version: 1, revision: index + 1,
                profiles: [{ subscription: 'fixture', id: 'a'.repeat(64) }],
                source: { mode, devices }, lists,
            };
            const stored = JSON.stringify(plan);
            if (mode === 'all' && panelRuntime) {
                const profiles = [1, realityPort].map((port, index) => {
                    const fixture = fixtureProfile(flow);
                    return {
                        id: (index === 0 ? 'b' : 'a').repeat(64), name: 'Isolated REALITY fixture',
                        host: fixture.host, port, uuid: fixture.id, sni: fixture.serverName,
                        fingerprint: fixture.fingerprint, publicKey: fixture.publicKey, shortId: fixture.shortId,
                        flow: fixture.flow, transport: 'raw',
                    };
                });
                const runtimePlan = { ...plan, profiles: profiles.map(({ id }) => ({ subscription: 'fixture', id })) };
                const settings = { version: 1, source: 'https://subscriptions.example/fixture', enabled: false, intervalHours: 6, priorities: [] };
                const snapshots = { version: 1, current: { profiles } };
                files.push(['state/tunnel-plan.json', Buffer.from(JSON.stringify(runtimePlan))],
                    ['state/fixture/settings.json', Buffer.from(JSON.stringify(settings))],
                    ['state/fixture/snapshots.json', Buffer.from(JSON.stringify(snapshots))]);
            }
            writeFileSync(planFile, stored, { mode: 0o600 });
            const result = spawnSync(manager, ['compile-tunnel-policy', '--root', root], {
                encoding: 'utf8', windowsHide: true, timeout: 8000,
            });
            if (result.status !== 0) throw new Error(`Fixture policy compilation failed for ${suffix}`, { cause: result.error });
            const { state, policy } = JSON.parse(result.stdout);
            const destinations = [
                ...policy.domains.map((domain) => `domain ${domain}`),
                ...policy.ipv4.map((prefix) => `ipv4 ${prefix}`),
                ...policy.ipv6.map((prefix) => `ipv6 ${prefix}`),
            ];
            const expectedDestinations = ['domain selected.policy.invalid',
                ...(panelRuntime ? ['domain private.policy.invalid'] : []),
                'ipv4 198.51.100.5/32', 'ipv6 2001:db8:61:2::5/128'];
            if (state !== 'tunnel-policy-compiled' || policy.revision !== plan.revision ||
                policy.source.mode !== mode || (policy.source.devices ?? []).join(',') !== devices.join(',') ||
                destinations.join('\n') !== expectedDestinations.join('\n') ||
                JSON.stringify(policy).includes('fixture') || readFileSync(planFile, 'utf8') !== stored) {
                throw new Error(`Unexpected fixture policy for ${suffix}`);
            }
            files.push([`plan-${suffix}`, Buffer.from([policy.source.mode, ...(policy.source.devices ?? []), ''].join('\n'))]);
            if (mode === 'all') files.push(['plan-destinations', Buffer.from(`${destinations.join('\n')}\n`)]);
        }
    } finally {
        rmSync(planFile, { force: true });
        rmdirSync(root);
    }
    return files;
}

const planFiles = compileFixturePlans();
if (validatePlanOnly) {
    console.log('Validated five compiled source policies and the combined destination list');
    process.exit(0);
}

const helper = readFileSync(new URL('manager/flint-policy-helper-arm64', out));
const xray = readFileSync(new URL('flint-cores/xray', out));
const assets = JSON.parse(readLabScript('core-assets.json'));
const sha256 = (value) => createHash('sha256').update(value).digest('hex');
const xrayHash = sha256(xray);
if (xrayHash !== assets.find(({ core, platform }) => core === 'xray' && platform === 'linux-arm64').binarySha256) {
    throw new Error('ARM64 Xray does not match the verified release');
}

const files = [
    ['helper', helper], ['xray', xray], ['netns.sh', Buffer.from(readLabScript('flint-policy-netns.sh'))],
    ['server.json', Buffer.from(JSON.stringify(server))], ['client.json', Buffer.from(JSON.stringify(client))],
    ['client-quic.json', Buffer.from(JSON.stringify(quicClient))],
    ['lease.sh', Buffer.from(readLabScript('flint-policy-lease.sh'))],
    ['lease-clock.sh', Buffer.from(readLabScript('flint-lease-clock.sh'))],
    ['tv-policy.sh', Buffer.from(readLabScript('flint-tv-policy.sh'))],
    ['split-policy.sh', Buffer.from(readLabScript('flint-split-lease.sh'))],
    ['client-tv.json', Buffer.from(JSON.stringify(tvClient))],
    ...planFiles,
];
const manager = panelRuntime ? readFileSync(new URL('manager/reality-lab-linux-arm64', out)) : null;
if (manager) {
    files.push(['manager', manager], ['panel-tunnel.sh', Buffer.from(readLabScript('flint-panel-tunnel.sh'))],
        ['lan-policy.sh', Buffer.from(readLabScript('../routing/lan-policy.sh'))],
        ['lan-policy-lease.sh', Buffer.from(readLabScript('flint-lan-policy-lease.sh'))],
        ['client-lease.json', Buffer.from(JSON.stringify(leaseClient))]);
}
const payload = Buffer.concat([...files.flatMap(([filename, contents]) => tarEntry(filename, contents)), Buffer.alloc(1024)]);
const token = randomBytes(12).toString('hex');
const program = ['flint-network-snapshot.sh', 'flint-client-audit.sh', 'flint-stock-route-list.sh', 'flint-policy.sh']
    .map(readLabScript).join('\n');
const args = [xrayHash, sha256(helper), token];
if (selectedClient !== undefined) args.push(selectedClient);
if (manager) args.push('--panel-runtime', sha256(manager));
let result;
try {
    result = runFlintSSH(host, program, args, payload);
} finally {
    payload.fill(0);
    for (const [, config] of files.slice(3)) config.fill(0);
}

const lines = result.stdout?.toString('utf8').split(/\r?\n/) ?? [];
const checks = lines.flatMap((line) => /^PASS ([a-z0-9-]+)$/.exec(line)?.[1] ?? []);
const failures = lines.flatMap((line) => /^ERROR ([a-z0-9-]+)$/.exec(line)?.[1] ?? []);
const network = lines.flatMap((line) => /^NETWORK (baseline-(?:matched|differed))$/.exec(line)?.[1] ?? [])[0];
const stockList = lines.map((line) => /^STOCK_LIST (\d+) (\d+) (\d+)$/.exec(line)).find(Boolean);
const networkChecks = Object.fromEntries(lines.flatMap((line) => {
    const label = /^NETWORK_ITEM ([a-z0-9_-]+) (matched|differed)$/.exec(line);
    return label ? [[label[1], label[2]]] : [];
}));
const clientPreflight = Object.fromEntries(lines.flatMap((line) => {
    const item = /^PREFLIGHT ([a-z0-9-]+) (verified=true|verified=false|present|not-observed)$/.exec(line);
    return item ? [[item[1], item[2]]] : [];
}));
const required = panelRuntime ? [
    'isolated-client-created', 'saved-plan-ipsets', 'panel-stale-revision-rejected', 'panel-competing-policy-refused',
    'panel-owned-route-collision', 'panel-dns-tcp-udp-ipv4-ipv6', 'panel-dns-listener-private',
    'panel-dns-fail-closed', 'panel-restored-dns',
    'panel-started-and-routed', 'panel-protects-after-crash', 'panel-stopped-and-restored',
    'panel-recovered-after-manager-crash',
    'lan-adapter-lease-traffic', 'lan-adapter-deadline-reverted',
    'isolated-namespaces-removed', 'temporary-files-removed',
] : ['isolated-client-created', 'direct-path-baseline', 'startup-guard-ipv4-ipv6',
    'reality-routes-ipv4-ipv6', 'crash-guard-ipv4-ipv6', 'forward-guard-without-redirect',
    'route-recovery-ipv4-ipv6', 'isolated-namespaces-removed', 'temporary-files-removed',
    'udp-dns-direct-baseline', 'http3-direct-baseline', 'udp-dns-guard-before-start',
    'udp-dns-through-reality', 'vision-default-quic-blocked', 'udp-dns-crash-guard',
    'udp-dns-guard-without-redirect', 'udp-dns-recovery', 'http3-through-reality',
    'split-destinations-for-both-clients', 'split-protection-for-both-clients', 'split-multiple-client-rollback',
    'saved-plan-ipsets', 'saved-plan-mac-include', 'saved-plan-mac-exclude', 'saved-plan-mac-guard',
    'split-lease-classifies-dns', 'split-lease-two-clients', 'split-lease-restored',
    'split-media-path-counters',
    'http3-crash-guard', 'classified-domain-ipv4-ipv6', 'selected-source-only',
    'domain-guard-through-resolver-restart', 'leased-rule-source-scope', 'lease-rollback-after-installer-exit',
    'alternative-policy-baseline', 'whole-source-via-reality', 'no-alternative-route-without-reality',
    'alternative-route-restored', 'tv-ipv4-and-dns-via-reality', 'tv-udp443-fast-reject',
    'tv-fail-closed', 'tv-lease-restored'];
const passed = result.status === 0 && required.every((check) => checks.includes(check)) && network === 'baseline-matched' &&
    Object.keys(networkChecks).length === 12 &&
    lines.includes('FLINT_POLICY_TRIAL_V1') && lines.includes('FLINT_POLICY_TRIAL_END');
const report = {
    time: new Date().toISOString(),
    scope: panelRuntime ? 'Tunnel panel lifecycle in the isolated REALITY network'
        : 'Isolated REALITY routing, a competing marked route, and a timed television policy',
    passed, checks, network, networkChecks,
    ...(stockList ? { stockList: { domains: +stockList[1], ipv4: +stockList[2], ipv6: +stockList[3] } } : {}),
    ...(selectedClient === undefined ? {} : { clientPreflight }),
    ...(passed ? {} : { failures: failures.length > 0 ? failures : ['ssh-incomplete'],
        diagnostics: lines.filter((line) => line.startsWith('DIAG ')).slice(0, 40) }),
};
const reportFile = panelRuntime ? 'flint-policy-panel-runtime.json'
    : splitFixture ? 'flint-policy-split-fixture.json' : 'flint-policy-tv-fixture.json';
writeFileSync(new URL(reportFile, out), `${JSON.stringify(report, null, 2)}\n`);
console.log(JSON.stringify(report, null, 2));
if (!passed) process.exitCode = 1;
