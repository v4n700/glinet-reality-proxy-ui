import { execFile, spawn, spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { mkdir, rename, writeFile } from 'node:fs/promises';
import { connect, createServer, isIP } from 'node:net';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { loopback, socksConfig, supportsProfile } from '../lib/core-config.mjs';
import { decodeSubscription, parseRealityLink } from '../lib/reality-profile.mjs';
import { dpapi } from '../lib/windows-protection.mjs';
import { probeFlint } from './probe-flint.mjs';

const runCommand = promisify(execFile);
const cores = ['xray', 'sing-box'];
const maximumSubscription = 1024 * 1024;
const output = new URL('../out/', import.meta.url);
const protectedInput = new URL('../local/reality-probe.dpapi', import.meta.url);
const flint = process.argv[2] === '--flint';
const usePasswall2 = process.argv.includes('--passwall2');
const useManager = process.argv.includes('--manager');
const wanYoutube = process.argv.includes('--wan-youtube');
const wanTVNetwork = process.argv.includes('--wan-tv-network');
const tvOption = process.argv.indexOf('--tv-trial');
const lanPolicy = process.argv.includes('--lan-policy');
const lanSplit = lanPolicy || process.argv.includes('--lan-split');
const mediaProof = process.argv.includes('--media-proof');
const tvTrial = tvOption !== -1 || lanSplit;
const tvTCP = process.argv.includes('--tv-tcp');
const tvDoH = process.argv.includes('--tv-doh');
const tvWithoutAmnezia = lanSplit || process.argv.includes('--tv-without-amnezia');
const tvCandidateOption = process.argv.indexOf('--tv-candidate');
const tvCandidate = tvCandidateOption === -1 ? 0 : Number(process.argv[tvCandidateOption + 1]);
const scope = lanSplit ? 'Timed REALITY split routing on the primary LAN'
    : tvTrial ? 'Timed REALITY trial for one LAN television'
    : wanTVNetwork ? 'Google TV connectivity and public YouTube endpoints through WAN-bound REALITY'
    : wanYoutube ? 'Flint 2 YouTube HTTPS over REALITY with WAN-bound Xray socket'
    : flint ? 'Flint 2 local SOCKS TCP HTTPS' : 'Windows local SOCKS TCP HTTPS';
const report = { time: new Date().toISOString(), scope, outcomes: [] };
if (usePasswall2) report.xrayOutboundGenerator = 'PassWall2 26.12.1-1';
if (useManager) {
    report.xrayOutboundGenerator = tvTrial
        ? 'PassWall2 26.12.1-1 with a Go manager readiness probe'
        : 'Go manager with PassWall2 26.12.1-1';
}

function selectProfiles(profiles, limit = 3) {
    const candidates = [];
    const endpoints = new Set();
    for (const profile of [...profiles.filter(({ country }) => country === 'FI'),
        ...profiles.filter(({ country }) => country === 'SE'), ...profiles]) {
        const key = `${profile.host}:${profile.serverPort}:${profile.serverName}`;
        if (endpoints.has(key)) continue;
        endpoints.add(key);
        candidates.push(profile);
        if (candidates.length === limit) break;
    }
    return candidates;
}

async function downloadSubscription(secret) {
    let url;
    try { url = new URL(secret); } catch { throw new Error('invalid-subscription-url'); }
    const host = url.hostname.replace(/\.$/, '');
    if (url.protocol !== 'https:' || url.username || url.password || url.port || url.hash ||
        isIP(host) || !/^(?:[a-z0-9-]+\.)+[a-z0-9-]+$/.test(host) || /\.(?:local|localhost)$/.test(host)) {
        throw new Error('invalid-subscription-url');
    }
    let response;
    try {
        response = await fetch(url, { redirect: 'manual', signal: AbortSignal.timeout(12000) });
    } catch (error) {
        const code = error.cause?.code;
        if (error.name === 'TimeoutError' || code === 'UND_ERR_CONNECT_TIMEOUT') throw new Error('subscription-timeout');
        if (['ENOTFOUND', 'EAI_AGAIN'].includes(code)) throw new Error('subscription-dns-failed');
        if (code && /^(CERT_|ERR_TLS_|UNABLE_TO_|SELF_SIGNED_|DEPTH_ZERO_)/.test(code)) throw new Error('subscription-tls-failed');
        throw new Error('subscription-connection-failed');
    }
    if (!response.ok || !response.body) throw new Error(`subscription-http-${response.status}`);

    const type = response.headers.get('content-type')?.toLowerCase() ?? '';
    report.download = { media: type.includes('html') ? 'html' : type.includes('json') ? 'json' : type.includes('text') ? 'text' : 'other' };

    const reader = response.body.getReader();
    const decoder = new TextDecoder('utf-8', { fatal: true });
    let text = '';
    let size = 0;
    try {
        for (;;) {
            const { done, value } = await reader.read();
            if (done) return text + decoder.decode();
            size += value.byteLength;
            if (size > maximumSubscription) throw new Error('subscription-too-large');
            text += decoder.decode(value, { stream: true });
        }
    } finally {
        await reader.cancel().catch(() => {});
    }
}

async function nextPort() {
    const server = createServer();
    return new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, loopback, () => {
            const { port } = server.address();
            server.close((error) => error ? reject(error) : resolve(port));
        });
    });
}

async function waitForSocks(child, port) {
    for (let attempt = 0; attempt < 60 && child.exitCode === null && child.signalCode === null && child.pid; attempt += 1) {
        const reachable = await new Promise((resolve) => {
            const socket = connect({ host: loopback, port });
            socket.setTimeout(100);
            socket.once('timeout', () => { socket.destroy(); resolve(false); });
            socket.once('error', () => resolve(false));
            socket.once('connect', () => { socket.destroy(); resolve(true); });
        });
        if (reachable) return true;
        await delay(50);
    }
    return false;
}

async function probe(core, profile, generator) {
    if (!supportsProfile(core, profile)) {
        return { core, state: 'profile-parameter-unsupported' };
    }
    const port = await nextPort();
    const executable = fileURLToPath(new URL(`cores/${core}.exe`, output));
    const configData = socksConfig(core, port, profile);
    if (core === 'xray' && generator) configData.outbounds = [generator(profile)];
    const config = Buffer.from(JSON.stringify(configData));
    const configArgument = core === 'xray' ? 'stdin:' : 'stdin';
    const validate = core === 'xray' ? ['run', '-test'] : ['check'];
    const validation = spawnSync(executable, [...validate, '-c', configArgument], {
        input: config, stdio: ['pipe', 'ignore', 'ignore'], timeout: 5000, windowsHide: true,
    });
    if (validation.status !== 0) {
        config.fill(0);
        return { core, state: 'config-rejected' };
    }

    const child = spawn(executable, ['run', '-c', configArgument], {
        stdio: ['pipe', 'ignore', 'ignore'], windowsHide: true,
    });
    child.on('error', () => {});
    child.stdin.on('error', () => {});
    child.stdin.end(config, () => config.fill(0));

    try {
        if (!await waitForSocks(child, port)) return { core, state: 'socks-unavailable' };
        const { stdout } = await runCommand('curl.exe', [
            '--disable', '--silent', '--fail', '--noproxy', '', '--proxy', `socks5h://${loopback}:${port}`,
            '--max-time', '8', '--output', 'NUL', '--write-out', '%{http_code} %{time_starttransfer}',
            '--header', 'Accept: application/dns-message',
            'https://cloudflare-dns.com/dns-query?dns=AAABAAABAAAAAAAAB2V4YW1wbGUDY29tAAABAAE',
        ], { timeout: 10000, windowsHide: true });
        const [code, seconds] = stdout.trim().split(' ');
        return /^2\d\d$/.test(code) && Number.isFinite(Number(seconds))
            ? { core, state: 'passed', httpsStatus: Number(code), httpsFirstByteMs: Math.round(Number(seconds) * 1000) }
            : { core, state: 'unexpected-https-response' };
    } catch (error) {
        const curlErrors = new Map([
            [7, 'socks-connection-failed'], [28, 'probe-timeout'], [35, 'https-tls-failed'],
            [56, 'connection-reset'], [60, 'https-certificate-rejected'], [97, 'socks-upstream-failed'],
        ]);
        return { core, state: curlErrors.get(error.code) ?? 'https-probe-failed' };
    } finally {
        config.fill(0);
        if (child.pid && child.exitCode === null && child.signalCode === null) {
            await new Promise((resolve) => { child.once('exit', resolve); child.kill(); });
        }
    }
}

let phase = 'input';
try {
    if ((useManager && (!flint || usePasswall2)) || ((wanYoutube || wanTVNetwork || tvTrial) && !useManager) ||
        [wanYoutube, wanTVNetwork, tvTrial].filter(Boolean).length > 1 || ((tvTCP || tvDoH || tvWithoutAmnezia) && !tvTrial) ||
        (lanSplit && (tvOption !== -1 || tvTCP)) ||
        (mediaProof && (!lanSplit || lanPolicy)) ||
        (tvCandidateOption !== -1 && (!tvTrial || !Number.isInteger(tvCandidate) || tvCandidate < 1 || tvCandidate > 16))) {
        throw new Error('flint-manager-arguments');
    }
    const readSaved = process.argv[2] === '--saved' || flint;
    const remember = process.argv[2] === '--remember';
    const privateBytes = readSaved ? dpapi('Unprotect', readFileSync(protectedInput)) : readFileSync(0);
    const input = privateBytes.toString('utf8').trim();
    privateBytes.fill(0);
    if (!input || input.length > 4096) throw new Error('invalid-input');
    const passwall2 = usePasswall2 ? await import('./passwall2/xray-outbound.mjs') : null;
    const importChecks = { equivalent: 0, different: 0, unavailable: 0 };
    const managedLinks = useManager ? new WeakMap() : null;
    const inspect = (link, profile) => {
        managedLinks?.set(profile, link);
        if (!passwall2) return;
        try { importChecks[passwall2.comparePasswall2Import(link, profile)] += 1; }
        catch { importChecks.unavailable += 1; }
    };
    phase = 'subscription';
    let subscription;
    if (input.startsWith('vless://')) {
        const profile = parseRealityLink(input);
        if (profile) inspect(input, profile);
        subscription = { format: 'share-link', received: 1, profiles: profile ? [profile] : [], unsupported: 0 };
    } else {
        const body = await downloadSubscription(input);
        phase = 'subscription-format';
        subscription = decodeSubscription(body, inspect);
    }
    const { format, received, profiles, unsupported, rejected } = subscription;
    report.subscription = { format, received, supportedReality: profiles.length, unsupportedVless: unsupported, rejected };
    if (passwall2) report.passwall2ImportChecks = importChecks;
    if (!profiles.length) throw new Error('no-supported-reality');
    if (remember) {
        phase = 'save';
        const source = Buffer.from(input);
        let protectedSource;
        try { protectedSource = dpapi('Protect', source); } finally { source.fill(0); }
        await mkdir(new URL('../local/', import.meta.url), { recursive: true });
        const temporarySource = new URL(`../local/.reality-${process.pid}.tmp`, import.meta.url);
        await writeFile(temporarySource, protectedSource, { flag: 'wx' });
        await rename(temporarySource, protectedInput);
        report.inputSaved = true;
    }
    phase = 'probe';
    const candidates = selectProfiles(profiles, wanTVNetwork ? 16 : lanSplit ? Math.max(8, tvCandidate) : (tvCandidate || 3));
    const generator = passwall2?.passwall2Outbound;
    if (tvTrial) {
        const { testFlintReality } = await import('./flint-tv-trial.mjs');
        if (tvCandidate && !candidates[tvCandidate - 1]) throw new Error('flint-tv-candidate-unavailable');
        const selected = tvCandidate && !lanSplit ? [candidates[tvCandidate - 1]] : candidates;
        Object.assign(report, await testFlintReality(process.argv[3], lanSplit ? undefined : process.argv[tvOption + 1], selected,
            managedLinks, { tcpOnly: tvTCP, candidate: tvCandidate, forceDoH: tvDoH || lanSplit,
                withoutAmnezia: tvWithoutAmnezia, lanSplit, mediaProof, lanPolicy }));
    } else if (flint) {
        const wanProbe = wanTVNetwork ? 'tv-network' : wanYoutube ? 'wan-youtube' : '';
        Object.assign(report, probeFlint(process.argv[3], candidates, generator, managedLinks, wanProbe));
    } else {
        for (const [index, candidate] of candidates.entries()) {
            const number = index + 1;
            const profile = { country: candidate.country, fingerprint: candidate.fingerprint, vision: !!candidate.flow };
            for (const core of cores) report.outcomes.push({ candidate: number, profile, ...await probe(core, candidate, generator) });
            if (report.outcomes.some(({ state }) => state === 'passed')) break;
        }
    }
    const responded = wanTVNetwork
        ? Object.values(report.tvNetwork).some((candidate) => Object.values(candidate).some(({ state }) => state === 'response'))
        : report.outcomes.some(({ state }) => state === 'passed');
    if (!responded || (flint && report.network !== 'baseline-matched')) process.exitCode = 1;
} catch (error) {
    const code = error.message;
    report.failure = /^(invalid-input|invalid-subscription-url|subscription-http-\d{3}|subscription-too-large|subscription-timeout|subscription-dns-failed|subscription-tls-failed|subscription-connection-failed|no-supported-reality|flint-[a-z0-9-]+)$/.test(code)
        ? code : `${phase}-failed`;
    process.exitCode = 1;
}

await mkdir(output, { recursive: true });
const temporary = new URL(`reality-probe-${process.pid}.tmp`, output);
await writeFile(temporary, `${JSON.stringify(report, null, 2)}\n`, { flag: 'wx' });
const reportFile = lanPolicy ? 'flint-lan-policy-trial.json' : mediaProof ? 'flint-lan-media-trial.json'
    : lanSplit ? 'flint-lan-split-trial.json'
    : tvTrial ? `flint-tv-${tvWithoutAmnezia ? 'solo-' : ''}trial.json`
    : `${flint ? 'flint' : 'reality'}${usePasswall2 ? '-passwall2' : useManager ? '-manager' : ''}${wanYoutube ? '-wan-youtube' : wanTVNetwork ? '-wan-tv-network' : ''}-probe.json`;
await rename(temporary, new URL(reportFile, output));
console.log(JSON.stringify(report, null, 2));
