import { createHash, randomBytes, randomInt } from 'node:crypto';
import { readFileSync, writeFileSync } from 'node:fs';
import { isIP } from 'node:net';
import { createInterface } from 'node:readline/promises';
import { readLabScript, runFlintSSHProgress, tarEntry } from './probe-flint.mjs';
import { tvXrayConfig } from './flint-tv-xray.mjs';

const out = new URL('../out/', import.meta.url);
const digest = (data) => createHash('sha256').update(data).digest('hex');

async function compareMediaAddresses(counters) {
    const console = createInterface({ input: process.stdin, output: process.stdout, historySize: 0 });
    try {
        const signal = AbortSignal.timeout(180000);
        for (;;) {
            const input = (await console.question('Вставь Remote Address запроса videoplayback (IPv4 или IPv4:443, несколько через пробел). Enter без адреса пропустит сверку.\n> ', { signal })).trim();
            if (!input) return { state: 'address-not-provided' };
            const addresses = [...new Set(input.split(/[\s,]+/).map((value) => value.replace(/:443$/, '')))];
            if (addresses.length > 4 || addresses.some((address) => isIP(address) !== 4)) {
                process.stdout.write('Нужны только IPv4-адреса, без URL.\n');
                continue;
            }
            const endpoints = addresses.map((address) => {
                const reality = counters.reality.get(address) ?? { packets: 0, bytes: 0 };
                const direct = counters.direct.get(address) ?? { packets: 0, bytes: 0 };
                const state = reality.bytes ? (direct.bytes ? 'mixed' : 'reality')
                    : direct.bytes ? 'direct' : 'no-traffic';
                return { state, reality, direct };
            });
            return { state: 'compared', endpoints };
        }
    } catch (error) {
        if (error.code === 'ABORT_ERR' || error.code === 'ERR_USE_AFTER_CLOSE') return { state: 'address-not-provided' };
        throw error;
    } finally {
        console.close();
    }
}

export async function testFlintReality(host, selectedClient, profiles, managedLinks, { tcpOnly, candidate, forceDoH, withoutAmnezia, lanSplit, mediaProof, lanPolicy }) {
    if (isIP(host ?? '') !== 4 || (!lanSplit && (isIP(selectedClient ?? '') !== 4 || host === selectedClient))) {
        throw new Error('flint-tv-client-required');
    }
    const fixture = JSON.parse(readFileSync(new URL(lanSplit ? 'flint-policy-split-fixture.json' : 'flint-policy-tv-fixture.json', out)));
    if (!fixture.passed || !fixture.checks.includes('tv-lease-restored') ||
        ((tcpOnly || candidate) && !fixture.checks.includes('tv-udp443-fast-reject')) ||
        (!lanSplit && fixture.clientPreflight?.['dhcp-neighbour-match'] !== 'verified=true') ||
        (lanSplit && (!fixture.checks.includes('split-lease-restored') || !fixture.stockList?.domains)) ||
        (mediaProof && !fixture.checks.includes('split-media-path-counters'))) {
        throw new Error('flint-tv-fixture-unverified');
    }
    if (lanPolicy) {
        const adapted = JSON.parse(readFileSync(new URL('flint-policy-panel-runtime.json', out)));
        if (!adapted.passed || !adapted.checks.includes('lan-adapter-deadline-reverted') ||
            adapted.network !== 'baseline-matched') throw new Error('flint-lan-adapter-lease-unverified');
    }

    const asset = JSON.parse(readLabScript('core-assets.json'))
        .find(({ core, platform }) => core === 'xray' && platform === 'linux-arm64');
    const xray = readFileSync(new URL('flint-cores/xray', out));
    const manager = readFileSync(new URL('manager/reality-subscriptions-linux-arm64', out));
    const helper = readFileSync(new URL('manager/flint-policy-helper-arm64', out));
    if (digest(xray) !== asset.binarySha256) throw new Error('flint-binary-hash');

    const proxyPort = randomInt(22000, 30000);
    const dnsPort = proxyPort + 1;
    const quicProbePort = proxyPort + 2;
    const statsPort = proxyPort + 3;
    const files = [
        ['xray', xray], ['manager', manager], ['helper', helper],
        ['lease.sh', Buffer.from(readLabScript(lanPolicy ? 'flint-lan-policy-lease.sh' : lanSplit ? 'flint-split-lease.sh' : 'flint-tv-policy.sh'))],
        ['lease-clock.sh', Buffer.from(readLabScript('flint-lease-clock.sh'))],
    ];
    if (lanPolicy) files.push(['lan-policy.sh', Buffer.from(readLabScript('../routing/lan-policy.sh'))]);
    for (const [index, profile] of profiles.entries()) {
        const link = managedLinks.get(profile);
        if (!link || Buffer.byteLength(link) > 4096) throw new Error('flint-manager-profile');
        files.push([`profile-${index + 1}.uri`, Buffer.from(link)]);
        for (const mode of ['raw', 'doh']) {
            const config = tvXrayConfig(profile, {
                proxyPort, dnsPort, quicProbePort, statsPort, resolver: '1.1.1.1',
                wan: 'flint-wan-placeholder', doh: mode === 'doh',
            });
            files.push([`client-${index + 1}-${mode}.json`, Buffer.from(JSON.stringify(config))]);
        }
    }
    const payload = Buffer.concat([...files.flatMap(([filename, contents]) => tarEntry(filename, contents)), Buffer.alloc(1024)]);
    for (const [, data] of files.slice(5)) data.fill(0);

    const progressPath = new URL(lanPolicy ? 'flint-lan-policy-progress.json' : mediaProof ? 'flint-lan-media-progress.json'
        : lanSplit ? 'flint-lan-split-progress.json' : `flint-tv-${withoutAmnezia ? 'solo-' : ''}progress.json`, out);
    const report = { time: new Date().toISOString(), stage: 'preflight', ready: false, rollback: false,
        udp443: tcpOnly ? 'reject' : 'proxy',
        ...(withoutAmnezia ? { amnezia: 'unverified' } : {}),
        ...(lanSplit ? { profileChecks: {}, ...(candidate ? { preferredCandidate: candidate } : {}) }
            : candidate ? { selectedCandidate: candidate } : {}),
        networkChecks: {}, probes: {}, outcomes: [] };
    const mediaCounters = { reality: new Map(), direct: new Map() };
    let mediaSnapshot = false;
    const save = () => writeFileSync(progressPath, `${JSON.stringify(report, null, 2)}\n`);
    const observe = (line) => {
        if (mediaProof && line.startsWith('MEDIA ')) {
            const counters = /^MEDIA (reality|direct) ([0-9.]+) (\d+) (\d+)$/.exec(line);
            if (counters && isIP(counters[2]) === 4) {
                mediaCounters[counters[1]].set(counters[2], { packets: +counters[3], bytes: +counters[4] });
            }
            if (line === 'MEDIA complete') mediaSnapshot = true;
            return;
        }
        const readiness = /^READY (\d{1,3})$/.exec(line);
        const count = /^TRAFFIC (\d+) (\d+) (\d+) (\d+) (\d+) (\d+)$/.exec(line);
        const stats = /^XRAY_BYTES (\d+) (\d+) (\d+)$/.exec(line);
        const wire = /^WIRE (\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+)$/.exec(line);
        const kick = /^KICK_STATUS (0|[1-5]\d\d)$/.exec(line);
        const dnsMode = /^MODE_DNS (raw|doh)$/.exec(line);
        const dnsCounts = /^DOH_COUNTS (\d+) (\d+) (\d+) (\d+) (\d+)$/.exec(line);
        const stockList = /^STOCK_LIST (\d+) (\d+) (\d+)$/.exec(line);
        const profile = /^PROFILE (before-switch|after-switch) ([1-9]\d?) (0|[1-5]\d\d) (0|[1-5]\d\d) (0|[1-5]\d\d) (0|[1-5]\d\d) (playable|unknown|unavailable|sign-in-required|bot-check)$/.exec(line);
        const chosen = /^PROFILE_SELECTED ([1-9]\d?)$/.exec(line);
        const probe = /^PROBE (raw|doh) (dns-udp|dns-tcp|http3) (passed|failed)$/.exec(line);
        const failure = /^ERROR ([a-z0-9-]+)$/.exec(line);
        const step = /^STEP ([a-z0-9-]+)$/.exec(line);
        const comparison = /^NETWORK_ITEM ([a-z0-9_-]+) (matched|differed)$/.exec(line);
        if (readiness) {
            report.ready = true;
            report.stage = 'active';
            report.readyAt = new Date().toISOString();
            console.log(lanPolicy
                ? `REALITY АКТИВЕН ДЛЯ LAN. Открой YouTube на компьютере и проверь видео. До автоотката примерно ${readiness[1]} секунд.`
                : lanSplit
                ? 'REALITY АКТИВЕН ДЛЯ LAN. Открой YouTube на компьютере и запусти видео. Тест продлится около двух минут.'
                : withoutAmnezia
                ? 'REALITY АКТИВЕН. Открой YouTube на телевизоре и запусти видео. Тест продлится около двух минут.'
                : 'Тестовый маршрут активен. Можно открыть YouTube на телевизоре.');
            if (mediaProof) console.log('В DevTools → Network отфильтруй videoplayback и сохрани Remote Address ответа 200 или 206, пока видео играет.');
        } else if (count) {
            const [packets, bytes, tcp, udp, dnsTCP, dnsUDP] = count.slice(1).map(Number);
            const previous = report.traffic ?? {};
            report.traffic = Object.fromEntries(Object.entries({ packets, bytes, tcp, udp, dnsTCP, dnsUDP })
                .map(([key, value]) => [key, Math.max(value, previous[key] ?? 0)]));
        } else if (stats) {
            const [deviceDownlink, mediaUplink, mediaDownlink] = stats.slice(1).map(Number);
            report.xrayBytes = { deviceDownlink, mediaUplink, mediaDownlink };
        } else if (wire) {
            const [dnsQueries, dnsReplies, tcpSYN, tcpSYNACK, tcpReset, tcpDownBytes, quicUp, quicDown] = wire.slice(1).map(Number);
            report.lanPackets = { dnsQueries, dnsReplies, tcpSYN, tcpSYNACK, tcpReset, tcpDownBytes, quicUp, quicDown };
        } else if (kick) {
            report.kickHTTPStatus = Number(kick[1]);
        } else if (dnsCounts) {
            const [received, upstreamOK, upstreamError, writes, busy] = dnsCounts.slice(1).map(Number);
            report.dohCounters = { received, upstreamOK, upstreamError, writes, busy };
        } else if (stockList) {
            const [domains, ipv4, ipv6] = stockList.slice(1).map(Number);
            report.stockList = { domains, ipv4, ipv6 };
        } else if (lanSplit && profile) {
            const [, phase, index, http, https, watch, cdn, playability] = profile;
            (report.profileChecks[phase] ??= {})[index] = {
                http: Number(http), https: Number(https), watch: Number(watch), cdn: Number(cdn), playability,
            };
        } else if (lanSplit && chosen) {
            report.selectedCandidate = Number(chosen[1]);
        } else if (probe) {
            report.probes[`${probe[1]}-${probe[2]}`] = probe[3];
        } else if (line === 'AMNEZIA awaiting-off') {
            report.stage = 'waiting-for-amnezia-off';
            report.amnezia = 'active';
            console.log('ГОТОВО К ВЫКЛЮЧЕНИЮ AMNEZIAWG. Выключи Primary Tunnel в панели Flint 2. Жди сообщения о готовности REALITY.');
        } else if (line === 'AMNEZIA inactive') {
            report.stage = 'preflight';
            report.amnezia = 'inactive';
            console.log('AmneziaWG выключен. Проверяется REALITY.');
        } else if (line === 'EVENT xray-stopped') {
            report.stage = 'tunnel-stopped';
        } else if (line === 'EVENT rollback-verified') {
            report.stage = 'rollback';
            report.rollback = true;
        } else if (line === 'MODE tcp') {
            report.udp443 = 'reject';
        } else if (dnsMode) {
            report.dnsMode = dnsMode[1];
        } else if (line === 'EVENT profile-revalidated') {
            report.profileRevalidated = true;
        } else if (line === 'FLINT_TV_TRIAL_V1') {
            report.routerStarted = true;
        } else if (step) {
            report.lastStep = step[1];
            if (lanSplit && step[1] === 'find-wan-profile') {
                console.log('Проверяются профили REALITY. Оставь AmneziaWG включённым до сообщения о готовности.');
            }
        } else if (comparison) {
            report.networkChecks[comparison[1]] = comparison[2];
        } else if (failure) {
            report.failure = failure[1];
            if (withoutAmnezia) console.log(`Тест прерван (${report.failure}). Дождись завершения PowerShell перед включением AmneziaWG.`);
        } else {
            return;
        }
        save();
    };

    save();
    const script = ['flint-network-snapshot.sh', 'flint-client-audit.sh', 'flint-stock-route-list.sh', 'flint-tv-trial.sh']
        .map(readLabScript).join('\n');
    const args = [lanSplit ? '-' : selectedClient, digest(xray), digest(manager), digest(helper),
        randomBytes(12).toString('hex'), proxyPort, dnsPort, quicProbePort, statsPort,
        tcpOnly ? 'tcp' : 'quic', candidate ? 'revalidate' : 'standard', forceDoH ? 'doh' : 'auto',
        withoutAmnezia ? 'without-amnezia' : 'standard', lanSplit ? 'split' : 'television', candidate || 0,
        mediaProof ? 'media' : lanPolicy ? 'lan-policy' : 'standard'];
    let status;
    try {
        status = await runFlintSSHProgress(host, script, args, payload, observe, lanSplit ? 480000 : withoutAmnezia ? 360000 : undefined);
    } finally {
        payload.fill(0);
    }
    const matched = Object.values(report.networkChecks).length === 10 &&
        Object.values(report.networkChecks).every((state) => state === 'matched');
    const proxiedResponse = !lanPolicy || (report.xrayBytes?.deviceDownlink ?? 0) > 0;
    report.passed = status === 0 && report.ready && report.rollback && matched &&
        (!withoutAmnezia || report.amnezia === 'inactive') && proxiedResponse;
    report.sshStatus = status;
    report.stage = report.passed ? 'complete' : 'error';
    report.network = matched ? 'baseline-matched' : 'unverified';
    if (report.passed) report.outcomes.push({ state: 'passed' });
    if (!report.passed && !report.failure) {
        report.failure = report.ready && matched && !proxiedResponse ? 'flint-lan-no-proxy-response'
            : report.routerStarted ? 'flint-tv-remote-incomplete' : 'flint-tv-ssh-session-failed';
    }
    save();
    if (withoutAmnezia && report.passed) console.log('ТЕСТ ЗАВЕРШЁН. Маршрут REALITY снят. Можно снова включить AmneziaWG.');
    if (lanPolicy && !report.passed && (matched || report.amnezia === 'active')) {
        console.log('ПРОГОН ЗАВЕРШЁН. Можно снова включить Primary Tunnel в панели Flint 2.');
    }
    if (mediaProof) {
        if (report.passed && mediaSnapshot) {
            report.mediaProof = { state: 'waiting-for-address' };
            save();
            report.mediaProof = await compareMediaAddresses(mediaCounters);
        } else {
            report.mediaProof = { state: 'snapshot-unavailable' };
        }
        save();
    }
    return report;
}
