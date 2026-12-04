import { execFile, spawn, spawnSync } from 'node:child_process';
import { generateKeyPairSync, randomBytes, randomUUID } from 'node:crypto';
import { mkdtemp, readFile, rm, rmdir } from 'node:fs/promises';
import { createServer } from 'node:http';
import { createSecureServer } from 'node:http2';
import { connect } from 'node:net';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { loopback, socksConfig } from '../lib/core-config.mjs';

const runCommand = promisify(execFile);
const sni = 'reality-lab.invalid';
const vision = 'xtls-rprx-vision';
const output = fileURLToPath(new URL('../out/', import.meta.url));
const bin = (name) => join(output, 'cores', `${name}.exe`);
const cli = process.argv.slice(2);
const usePasswall2 = cli.includes('--passwall2');
const openssl = cli.find((argument) => argument !== '--passwall2') ?? 'openssl';
const generator = usePasswall2 ? (await import('./passwall2/xray-outbound.mjs')).passwall2Outbound : null;
const scratch = await mkdtemp(join(output, 'core-test-'));
const proof = randomUUID();
const children = [];
const servers = [];
const files = [];
const debug = process.env.REALITY_LAB_DEBUG === '1';

async function listen(server) {
    servers.push(server);
    return new Promise((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, loopback, () => resolve(server.address().port));
    });
}

async function nextPort() {
    const reservation = createServer();
    const port = await listen(reservation);
    await new Promise((resolve) => reservation.close(resolve));
    return port;
}

async function testAndStart(name, config, port) {
    const configData = JSON.stringify(config);
    const configPath = name === 'xray' ? 'stdin:' : 'stdin';
    const validate = name === 'xray' ? ['run', '-test'] : ['check'];
    const result = spawnSync(bin(name), [...validate, '-c', configPath], {
        input: configData, encoding: 'utf8', timeout: 5000, windowsHide: true,
    });
    if (result.status !== 0) throw new Error(`${name} rejected synthetic fixture: ${result.stderr}`);

    const child = spawn(bin(name), ['run', '-c', configPath], { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
    children.push(child);
    let diagnostics = '';
    let failure;
    for (const stream of [child.stderr, child.stdout]) {
        stream.on('data', (data) => {
            diagnostics = (diagnostics + data).slice(-4096);
            if (debug) process.stderr.write(data);
        });
    }
    child.once('error', (error) => { failure = error; });
    child.stdin.once('error', (error) => { failure = error; });
    child.stdin.end(configData);

    for (let attempt = 0; attempt < 60; attempt += 1) {
        if (failure || child.exitCode !== null) break;
        const reachable = await new Promise((resolve) => {
            const socket = connect({ host: loopback, port });
            socket.setTimeout(150);
            socket.once('timeout', () => { socket.destroy(); resolve(false); });
            socket.once('error', () => resolve(false));
            socket.once('connect', () => { socket.destroy(); resolve(true); });
        });
        if (reachable) return child;
        await delay(50);
    }
    throw new Error(`${name} did not start: ${failure?.message ?? diagnostics}`);
}

async function stopChild(child) {
    if (child.exitCode !== null || child.signalCode !== null || !child.pid) return;
    await new Promise((resolve) => {
        child.once('exit', resolve);
        child.kill();
    });
}

try {
    const keyFile = join(scratch, 'tls.key');
    const certificate = join(scratch, 'tls.crt');
    files.push(keyFile, certificate);
    await runCommand(openssl, [
        'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '1',
        '-subj', `/CN=${sni}`, '-addext', `subjectAltName=DNS:${sni}`,
        '-keyout', keyFile, '-out', certificate,
    ], { timeout: 10000, windowsHide: true });

    const decoyPort = await listen(createSecureServer({
        key: await readFile(keyFile), cert: await readFile(certificate), minVersion: 'TLSv1.3', allowHTTP1: true,
    }, (_request, response) => response.end('local TLS fixture')));
    const originPort = await listen(createServer((_request, response) => response.end(proof)));
    const realityPort = await nextPort();
    const socksPort = await nextPort();
    const user = randomUUID();
    const shortId = randomBytes(4).toString('hex');
    const pair = generateKeyPairSync('x25519');
    const publicKey = pair.publicKey.export({ format: 'jwk' }).x;
    const xrayServer = {
        log: { loglevel: debug ? 'debug' : 'warning' },
        inbounds: [{
            listen: loopback, port: realityPort, protocol: 'vless',
            settings: { clients: [{ id: user, flow: vision }], decryption: 'none' },
            streamSettings: { network: 'raw', security: 'reality', realitySettings: {
                target: `${loopback}:${decoyPort}`, serverNames: [sni], show: debug,
                privateKey: pair.privateKey.export({ format: 'jwk' }).d, shortIds: [shortId],
            } },
        }],
        outbounds: [
            { protocol: 'blackhole', tag: 'reject' },
            { protocol: 'freedom', tag: 'fixture', settings: { finalRules: [
                { action: 'allow', network: 'tcp', ip: [loopback], port: originPort },
            ] } },
        ],
        routing: { rules: [{ type: 'field', ip: [loopback], port: originPort, outboundTag: 'fixture' }] },
    };

    await testAndStart('xray', xrayServer, realityPort);
    for (const fingerprint of ['chrome', 'firefox']) {
        const profile = { host: loopback, serverPort: realityPort, id: user, flow: vision,
            serverName: sni, fingerprint, publicKey, shortId };
        for (const name of ['xray', 'sing-box']) {
            const config = socksConfig(name, socksPort, profile);
            if (name === 'xray' && generator) config.outbounds = [generator(profile)];
            const client = await testAndStart(name, config, socksPort);
            try {
                const { stdout } = await runCommand('curl.exe', [
                    '--disable', '--fail', debug ? '--verbose' : '--silent', '--show-error', '--max-time', '6',
                    '--noproxy', '', '--socks5-hostname', `${loopback}:${socksPort}`, `http://${loopback}:${originPort}/`,
                ], { timeout: 8000, windowsHide: true });
                if (stdout !== proof) throw new Error(`${name} did not relay the fixture response`);
                const backend = name === 'xray' && generator ? ' (PassWall2 outbound)' : '';
                console.log(`${name}${backend} ${fingerprint}: VLESS + REALITY + Vision, TCP passed over loopback`);
            } finally {
                await stopChild(client);
            }
        }
    }
} finally {
    await Promise.all(children.map(stopChild));
    for (const server of servers) if (server.listening) server.close();
    await Promise.all(files.map((file) => rm(file, { force: true })));
    await rmdir(scratch);
}
