import { spawn, spawnSync } from 'node:child_process';
import { createHash, randomInt } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { isIP } from 'node:net';
import { socksConfig, supportsProfile } from '../lib/core-config.mjs';

export function tarEntry(name, content) {
    const header = Buffer.alloc(512);
    header.write(name, 0, 'ascii');
    header.write('0000600', 100, 'ascii');
    header.write('0000000', 108, 'ascii');
    header.write('0000000', 116, 'ascii');
    header.write(content.length.toString(8).padStart(11, '0'), 124, 'ascii');
    header.write('00000000000', 136, 'ascii');
    header.fill(0x20, 148, 156);
    header.write('0', 156, 'ascii');
    header.write('ustar\0' + '00', 257, 'ascii');
    const checksum = header.reduce((sum, byte) => sum + byte, 0);
    header.write(`${checksum.toString(8).padStart(6, '0')}\0 `, 148, 'ascii');
    return [header, content, Buffer.alloc((512 - (content.length % 512)) % 512)];
}

export function probeFlint(host, profiles, generator, managedLinks, wanProbe = '') {
    if (!isIP(host ?? '') || !process.stdin.isTTY) throw new Error('flint-terminal-required');
    const assets = JSON.parse(readFileSync(new URL('./core-assets.json', import.meta.url), 'utf8'));
    const linux = assets.filter(({ platform, core }) => platform === 'linux-arm64' && (!managedLinks || core === 'xray'));
    const port = randomInt(49152, 60999);
    const pieces = [];
    const configBuffers = [];

    for (const asset of linux) {
        const binary = readFileSync(new URL(`../out/flint-cores/${asset.core}`, import.meta.url));
        if (createHash('sha256').update(binary).digest('hex') !== asset.binarySha256) throw new Error('flint-binary-hash');
        pieces.push(...tarEntry(asset.core, binary));
        if (managedLinks) continue;
        for (const [index, profile] of profiles.entries()) {
            if (!supportsProfile(asset.core, profile)) continue;
            const configData = socksConfig(asset.core, port, profile);
            if (asset.core === 'xray' && generator) configData.outbounds = [generator(profile)];
            const config = Buffer.from(JSON.stringify(configData));
            configBuffers.push(config);
            pieces.push(...tarEntry(`${asset.core}-${index + 1}.json`, config));
        }
    }
    let managerHash;
    if (managedLinks) {
        const path = new URL('../out/manager/reality-subscriptions-linux-arm64', import.meta.url);
        const manager = readFileSync(path);
        managerHash = createHash('sha256').update(manager).digest('hex');
        pieces.push(...tarEntry('manager', manager));
        for (const [index, profile] of profiles.entries()) {
            const link = managedLinks.get(profile);
            if (!link || Buffer.byteLength(link) > 4096) throw new Error('flint-manager-profile');
            const buffer = Buffer.from(link);
            configBuffers.push(buffer);
            pieces.push(...tarEntry(`profile-${index + 1}.uri`, buffer));
        }
    }
    const payload = Buffer.concat([...pieces, Buffer.alloc(1024)]);
    for (const config of configBuffers) config.fill(0);
    const scripts = ['flint-network-snapshot.sh', 'flint-client-audit.sh', 'probe-flint.sh'];
    const script = scripts.map(readLabScript).join('\n');
    const args = [port, profiles.length, ...linux.map(({ binarySha256 }) => binarySha256)];
    if (managerHash) args.push(managerHash, 'manager');
    if (wanProbe) args.push(wanProbe);
    let result;
    try {
        result = runFlintSSH(host, script, args, payload);
    } finally {
        payload.fill(0);
    }
    const lines = result.stdout?.toString('utf8').split(/\r?\n/) ?? [];
    const first = lines.indexOf('GLINET_REALITY_FLINT_PROBE_V1');
    const last = lines.indexOf('GLINET_REALITY_FLINT_PROBE_END');
    if (result.status !== 0 || first < 0 || last <= first) {
        const error = lines.map((line) => line.match(/^ERROR (firmware|model|architecture|curl|jsonfilter|timeout|tar|sha256sum|ip|iptables-save|ip6tables-save|memory|tmp-space|socks-port-in-use|temporary-directory|transfer|xray-hash|sing-box-hash|manager-hash|xray-runtime|sing-box-runtime|cleanup|network-snapshot|wan-main-route)$/)).find(Boolean);
        if (error) throw new Error(`flint-${error[1]}`);
        if (result.status === 255) throw new Error('flint-ssh-session-failed');
        if (result.error?.code === 'ETIMEDOUT') throw new Error('flint-ssh-timeout');
        if (first < 0) throw new Error('flint-no-remote-start');
        if (lines.some((line) => /^RUNTIME xray [01]$/.test(line))) throw new Error('flint-remote-probe-incomplete');
        throw new Error('flint-remote-setup-incomplete');
    }
    const outcomes = [];
    const runtimeStatus = {};
    const tvNetwork = {};
    for (const line of lines.slice(first + 1, last)) {
        const runtime = line.match(/^RUNTIME (xray|sing-box) ([01])$/);
        if (runtime) runtimeStatus[runtime[1]] = runtime[2] === '1' ? 'ready' : 'unavailable';
        const probe = line.match(/^TV_NETWORK ([1-9]\d?) (connectivity-http|connectivity-https|youtube-api|youtube-watch|video-cdn|kick-home) (response|failed|timeout) (0|[1-5]\d\d) (absent|unknown|playable|unavailable|sign-in-required|bot-check)$/);
        if (probe && Number(probe[1]) <= profiles.length) {
            const [, candidate, endpoint, state, status, playability] = probe;
            (tvNetwork[candidate] ??= {})[endpoint] = {
                state, ...(status !== '0' ? { httpStatus: Number(status) } : {}),
                ...(playability !== 'absent' ? { playability } : {}),
            };
        }
        const outcome = line.match(/^RESULT ([1-3]) (xray|sing-box) (passed|runtime-unavailable|profile-parameter-unsupported|config-rejected|socks-unavailable|unexpected-https-response|probe-timeout|socks-upstream-failed|https-probe-failed)(?: (2\d\d) (\d+\.\d+))?$/);
        if (!outcome) continue;
        const [, number, core, state, status, seconds] = outcome;
        const candidate = Number(number);
        const profile = profiles[candidate - 1];
        if (!profile || (state === 'passed' && !status)) continue;
        outcomes.push({ candidate, core, state, profile: { country: profile.country, fingerprint: profile.fingerprint, vision: !!profile.flow },
            ...(status ? { httpsStatus: Number(status),
                [managedLinks ? 'httpsResponseMs' : 'httpsFirstByteMs']: Math.round(Number(seconds) * 1000) } : {}) });
    }
    const network = lines.slice(first + 1, last).find((line) => /^NETWORK baseline-(matched|differed)$/.test(line));
    const networkChecks = Object.fromEntries(lines.slice(first + 1, last).flatMap((line) => {
        const match = line.match(/^NETWORK_ITEM (ipv[46]-(?:rules|routes)|iptables[46]|uci-(?:network|firewall|dhcp|route_policy)) (matched|differed)$/);
        return match ? [[match[1], match[2]]] : [];
    }));
    return {
        platforms: ['linux-arm64'], runtime: runtimeStatus, outcomes, cleanup: 'verified',
        network: network?.slice('NETWORK '.length), networkChecks,
        ...(wanProbe === 'tv-network' ? { tvNetwork } : {}),
    };
}

export function readLabScript(name) {
    return readFileSync(new URL(name, import.meta.url), 'utf8').replace(/\r\n/g, '\n');
}

function prepareFlintSSH(host, script, args, payload) {
    if (!isIP(host ?? '') || !process.stdin.isTTY) throw new Error('flint-terminal-required');
    const escape = (value) => "'" + value.replaceAll("'", "'\\''") + "'";
    // Dropbear limits the length of the SSH command. Read exactly the script
    // prefix, leaving the following tar archive on stdin for the trial.
    const sentinel = '# GLINET_REALITY_SCRIPT_END';
    const source = Buffer.from(`${script}\n${sentinel}\n`);
    const bootstrap = [
        'script=$(dd bs=1 count="$1" 2>/dev/null) || exit 2',
        'shift',
        `case "$script" in *"${sentinel}") ;; *) exit 2 ;; esac`,
        'exec sh -c "$script" sh "$@"',
    ].join('\n');
    const command = ['sh', '-c', escape(bootstrap), 'sh', source.length, ...args.map((arg) => escape(String(arg)))].join(' ');
    return {
        args: [
            '-F', 'none', '-T', '-l', 'root', '-o', 'StrictHostKeyChecking=yes',
            '-o', 'UpdateHostKeys=no', '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=8',
            '-o', 'PreferredAuthentications=password', '-o', 'NumberOfPasswordPrompts=1', host, command,
        ],
        input: Buffer.concat([source, payload]),
        options: {
            stdio: ['pipe', 'pipe', 'inherit'], windowsHide: true,
            env: { ...process.env, SSH_ASKPASS_REQUIRE: 'never' },
        },
    };
}

export function runFlintSSH(host, script, args, payload) {
    const ssh = prepareFlintSSH(host, script, args, payload);
    try {
        return spawnSync('ssh', ssh.args, {
            ...ssh.options, input: ssh.input, timeout: 240000, maxBuffer: 128 * 1024,
        });
    } finally {
        ssh.input.fill(0);
    }
}

export async function runFlintSSHProgress(host, script, args, payload, onLine, timeout = 240000) {
    const ssh = prepareFlintSSH(host, script, args, payload);
    try {
        return await new Promise((resolve, reject) => {
            const child = spawn('ssh', ssh.args, { ...ssh.options, timeout });
            let pending = '';
            child.once('error', reject);
            child.once('close', (status) => resolve(status));
            child.stdout.setEncoding('utf8');
            child.stdout.on('data', (data) => {
                pending += data;
                let newline;
                while ((newline = pending.indexOf('\n')) >= 0) {
                    try {
                        onLine(pending.slice(0, newline).replace(/\r$/, ''));
                    } catch (error) {
                        child.kill();
                        reject(error);
                        return;
                    }
                    pending = pending.slice(newline + 1);
                }
                if (pending.length > 1024) child.kill();
            });
            child.stdin.on('error', () => {});
            child.stdin.end(ssh.input);
        });
    } finally {
        ssh.input.fill(0);
    }
}
