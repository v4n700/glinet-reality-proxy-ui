import { spawnSync } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { isIP } from 'node:net';
import { fileURLToPath } from 'node:url';
import { dpapi } from '../lib/windows-protection.mjs';

const backupLimit = 64 * 1024 * 1024;
const header = Buffer.from('GLINET_REALITY_RECOVERY_V1\n');
const separator = Buffer.from('\nGLINET_REALITY_ARCHIVE_START_V1\n');
const hash = (bytes) => createHash('sha256').update(bytes).digest('hex');

function verifyArchive(archive) {
    if (archive[0] !== 0x1f || archive[1] !== 0x8b) throw new Error('Missing gzip header.');
    const tar = spawnSync('tar.exe', ['-tzf', '-'], {
        input: archive, timeout: 30000, maxBuffer: 8 * 1024 * 1024, windowsHide: true, encoding: 'utf8',
    });
    if (tar.status !== 0) throw new Error('The saved OpenWrt archive failed validation.');
    const entries = new Map(tar.stdout.trim().split(/\r?\n/).map((name) => [name.replace(/^(\.\/|\/)/, ''), name]));
    for (const name of ['network', 'firewall', 'dhcp', 'route_policy']) {
        if (!entries.has(`etc/config/${name}`)) throw new Error(`The archive is missing etc/config/${name}.`);
    }
    return entries;
}

function splitPayload(payload) {
    const boundary = payload.indexOf(separator);
    if (!payload.subarray(0, header.length).equals(header) || boundary <= header.length) {
        throw new Error('The recovery frame is incomplete.');
    }
    return {
        runtime: payload.subarray(header.length, boundary),
        archive: payload.subarray(boundary + separator.length),
    };
}

function archiveEntry(archive, name) {
    const tar = spawnSync('tar.exe', ['-xOzf', '-', '--', name], {
        input: archive, timeout: 10000, maxBuffer: 2 * 1024 * 1024, windowsHide: true,
    });
    if (tar.status !== 0) throw new Error('A saved policy file could not be read.');
    return tar.stdout;
}

function destinationCounts(archive, name) {
    const content = archiveEntry(archive, name);
    const counts = { entries: 0, domains: 0, ipv4: 0, ipv6: 0, other: 0 };
    try {
        for (const line of content.toString('utf8').split(/\r?\n/)) {
            const value = line.trim();
            if (!value || value.startsWith('#')) continue;
            counts.entries += 1;
            const [address, mask] = value.split('/');
            const family = isIP(address);
            if (family && (mask === undefined || /^\d{1,3}$/.test(mask) && Number(mask) <= (family === 4 ? 32 : 128))) {
                counts[`ipv${family}`] += 1;
            } else if (/^(?:\*\.)?[a-z0-9_][a-z0-9_.-]*\.[a-z0-9_-]+\.?$/i.test(value)) {
                counts.domains += 1;
            } else {
                counts.other += 1;
            }
        }
        return counts;
    } finally {
        content.fill(0);
    }
}

function policyShape(archive, entries) {
    const config = archiveEntry(archive, entries.get('etc/config/route_policy'));
    const sections = new Map();
    const fields = new Map();
    const selectors = [];
    const allowed = /^(global|config|settings|policy|route_policy|tunnel|rule|group|default|vpn|network|domain|domains|domain_list|ip|ips|ip_list|source|dest|target|destination|from|to|type|mode|name|enable|enabled|disabled|killswitch|kill_switch|priority|priorities|list|key|id|use_vpn|route|mac|macs|exclude|included|excluded|invert|profile|profiles|interface|interfaces|proto|protocol|tunnel_id|domain_ip|ipset|device|devices|index|table|mark|vpn_id|strict|fallback|policy_mode|route_mode|config_id)$/;
    const policyField = /^(?:from|to|domain|ipset|vpn|route|tunnel|profile|kill|server|block|config)_[a-z]{2,18}(?:_[a-z]{2,18})?$/;
    const embeddedFiles = [...entries.keys()].filter((name) => name.startsWith('etc/route_policy/')).length;
    try {
        // Consume a whole quoted UCI value before looking for the next statement.
        const statements = config.toString('utf8').matchAll(/^[\t ]*(config|option|list)[\t ]+['"]?([a-z0-9_-]+)['"]?(?:[\t ]+('(?:[^']|'\\'')*'|"(?:[^"\\]|\\.)*"|[^\r\n]*))?/gmi);
        let current = 'unclassified';
        for (const [, kind, name, raw = ''] of statements) {
            const label = allowed.test(name) || policyField.test(name) ? name : 'other';
            if (kind === 'config') {
                current = label;
                sections.set(current, (sections.get(current) ?? 0) + 1);
            } else {
                const field = `${current}.${kind}.${label}`;
                fields.set(field, (fields.get(field) ?? 0) + 1);
                if (/^(from|to)(_|$)/.test(label)) {
                    const value = raw.trim().replace(/^(['"])([\s\S]*)\1$/, '$2').replace(/\\r\\n|\\[nr]|%0[ad]/gi, '\n');
                    let shape = { encoding: 'scalar', items: value ? 1 : 0, bytes: Buffer.byteLength(value) };
                    if (value.startsWith('/')) {
                        const name = entries.get(value.slice(1));
                        shape = { encoding: 'path', inArchive: !!name };
                        if (name && ['to_manual', 'to_list_external'].includes(label)) {
                            shape.destinations = destinationCounts(archive, name);
                        }
                    } else if (value.startsWith('[') || value.startsWith('{')) {
                        try {
                            const parsed = JSON.parse(value);
                            const cardinalities = Array.isArray(parsed)
                                ? [parsed.length] : Object.values(parsed).filter(Array.isArray).map((array) => array.length);
                            shape = { encoding: 'json', arrayLengths: cardinalities };
                        } catch {
                            shape = { encoding: 'structured-text' };
                        }
                    } else if (/\s|[,;]/.test(value)) {
                        shape = { encoding: 'text-list', items: value.split(/[\s,;]+/).filter(Boolean).length };
                    }
                    selectors.push({ field, ...shape });
                }
            }
        }
        return { sections: Object.fromEntries(sections), fields: Object.fromEntries(fields), selectors, embeddedFiles };
    } finally {
        config.fill(0);
    }
}

function verifyStored(path, includePolicy) {
    const encrypted = readFileSync(path);
    const decrypted = dpapi('Unprotect', encrypted);
    try {
        const { archive } = splitPayload(decrypted);
        const entries = verifyArchive(archive);
        console.log(`Backup verified: ${entries.size} archive entries, SHA-256 ${hash(encrypted)}`);
        if (includePolicy) console.log(JSON.stringify(policyShape(archive, entries), null, 2));
    } finally {
        decrypted.fill(0);
    }
}

function createBackup(host, port) {
    if (!process.stdin.isTTY) throw new Error('Run the backup from a local PowerShell window.');
    const test = Buffer.from('recovery-key-test');
    const testDecrypted = dpapi('Unprotect', dpapi('Protect', test));
    if (!testDecrypted.equals(test)) throw new Error('Windows DPAPI round-trip failed.');

    const capture = readFileSync(new URL('./capture.sh', import.meta.url), 'utf8').replace(/\r\n/g, '\n');
    const result = spawnSync('ssh', [
        '-F', 'none', '-T', '-p', port, '-l', 'root', '-o', 'StrictHostKeyChecking=yes',
        '-o', 'UpdateHostKeys=no', '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=8',
        '-o', 'PreferredAuthentications=password', '-o', 'NumberOfPasswordPrompts=1',
        host, `sh -c '${capture.replaceAll("'", "'\\''")}'`,
    ], {
        stdio: ['inherit', 'pipe', 'inherit'], timeout: 180000, maxBuffer: backupLimit,
        windowsHide: true, env: { ...process.env, SSH_ASKPASS_REQUIRE: 'never' },
    });
    if (result.status !== 0) {
        result.stdout?.fill(0);
        throw new Error('SSH backup did not finish.');
    }

    try {
        const { archive } = splitPayload(result.stdout);
        const entries = verifyArchive(archive);
        const encrypted = dpapi('Protect', result.stdout);
        const verified = dpapi('Unprotect', encrypted);
        try {
            if (!verified.equals(result.stdout)) throw new Error('Encrypted backup failed its integrity check.');
        } finally {
            verified.fill(0);
        }
        const directory = new URL('../local/backups/', import.meta.url);
        const name = `flint2-${new Date().toISOString().replaceAll(':', '-')}-${randomUUID().slice(0, 8)}.dpapi`;
        const path = new URL(name, directory);
        mkdirSync(directory, { recursive: true, mode: 0o700 });
        writeFileSync(path, encrypted, { flag: 'wx', mode: 0o600 });
        console.log(`Backup saved to ${fileURLToPath(path)}`);
        console.log(`Backup verified: ${entries.size} archive entries, SHA-256 ${hash(encrypted)}`);
    } finally {
        result.stdout.fill(0);
    }
}

try {
    const [mode, arg, port = '22', ...extra] = process.argv.slice(2);
    if (mode === '--capture' && isIP(arg ?? '') && /^\d{1,5}$/.test(port) && Number(port) > 0 && Number(port) <= 65535 && !extra.length) {
        createBackup(arg, port);
    } else if (['--verify', '--policy'].includes(mode) && arg && process.argv.length === 4) {
        verifyStored(arg, mode === '--policy');
    } else {
        console.error('Usage: node safety/backup.mjs --capture <LAN-IP> [port] | --verify <backup> | --policy <backup>');
        process.exitCode = 2;
    }
} catch (error) {
    console.error(error.message);
    process.exitCode = 1;
}
