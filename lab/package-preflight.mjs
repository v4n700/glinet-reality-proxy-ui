import { spawn, spawnSync } from 'node:child_process';
import { randomInt } from 'node:crypto';
import { mkdtempSync, readFileSync, readdirSync, rmdirSync, unlinkSync, writeFileSync } from 'node:fs';
import { isIP } from 'node:net';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';
import { fileURLToPath } from 'node:url';

const args = process.argv.slice(2);
const panel = args[0] === '--panel';
const installPreview = args[0] === '--install-preview';
const upgradePreview = args[0] === '--upgrade-preview';
const lifecycle = panel || args[0] === '--lifecycle';
const [host, feedPath, upgradeFrom, ...extra] = lifecycle || installPreview || upgradePreview ? args.slice(1) : args;
const version = /^0\.1\.0~preview[0-9]+-[0-9]+$/;
if (!isIP(host ?? '') || !feedPath || !process.stdin.isTTY || extra.length ||
    (upgradePreview ? !version.test(upgradeFrom ?? '') : upgradeFrom !== undefined)) {
    process.stderr.write('Run in a local terminal: node lab/package-preflight.mjs [--lifecycle|--panel|--install-preview|--upgrade-preview] <LAN-IP> <signed-feed-directory> [installed-version-for-upgrade]\n');
    process.exit(2);
}

const feed = resolve(feedPath);
const preview = /^0\.1\.0~preview[0-9]+-[12]$/;
const provenanceFiles = ['provenance.json', 'provenance.json.sig'];
const files = readdirSync(feed).filter((name) => lifecycle
    ? preview.test(name)
    : provenanceFiles.includes(name) ||
      /^(Packages(?:\.gz|\.sig)?|SHA256SUMS|reality-[a-f0-9]{16}\.pub|glinet-reality-(?:plugin|xray)_[a-z0-9.+~_-]+\.ipk)$/.test(name),
);
const release = lifecycle && files.length === 2 ? files[0].slice(0, -2) : '';
if (lifecycle) {
    if (files.length !== 2 || !files.includes(release + '-1') || !files.includes(release + '-2')) {
        throw new Error('signed snapshots must be revisions 1 and 2 of one preview version');
    }
} else {
    const required = ['Packages', 'Packages.gz', 'Packages.sig', 'SHA256SUMS'];
    const unique = [/^reality-.*\.pub$/, /^glinet-reality-plugin_/, /^glinet-reality-xray_/];
    if (!required.every((name) => files.includes(name)) ||
        !unique.every((pattern) => files.filter((name) => pattern.test(name)).length === 1)) {
        throw new Error('incomplete or ambiguous signed feed');
    }
    if (provenanceFiles.some((name) => files.includes(name))) {
        if (!provenanceFiles.every((name) => files.includes(name))) throw new Error('incomplete signed provenance');
        const verify = fileURLToPath(new URL('../packaging/provenance.mjs', import.meta.url));
        const result = spawnSync(process.execPath, [verify, 'verify', feed], { stdio: 'inherit', timeout: 15000 });
        if (result.status !== 0) throw new Error('feed provenance verification failed');
    }
}

const script = lifecycle ? './package-lifecycle.sh' : './package-preflight.sh';
const readScript = (name) => readFileSync(new URL(name, import.meta.url), 'utf8').replace(/\r\n/g, '\n');
const program = (panel ? readScript('./package-panel.sh') + '\n' : '') +
    (installPreview || upgradePreview ? readScript('./package-preview-install.sh') + '\n' : '') + readScript(script);
const port = randomInt(49152, 60999);
let remoteScript = program;
let archive;
const archiveOptions = { maxBuffer: 40 * 1024 * 1024, timeout: 15000, windowsHide: true };
if (panel) {
    const temporary = mkdtempSync(fileURLToPath(new URL('../out/flint-panel-', import.meta.url)));
    const runner = join(temporary, 'runner.sh');
    try {
        writeFileSync(runner, program);
        archive = spawnSync('tar.exe', ['-cf', '-', '-C', temporary, 'runner.sh', '-C', feed, ...files], archiveOptions);
    } finally {
        unlinkSync(runner);
        rmdirSync(temporary);
    }
    remoteScript = `
        set -eu
        umask 077
        boot=$(mktemp -d /tmp/glinet-reality-bootstrap.XXXXXX)
        trap 'rm -rf -- "$boot"' EXIT
        trap 'exit 1' HUP INT TERM
        tar -xf - -C "$boot"
        cat > "$boot/worker.sh" <<'REALITY_PANEL_WORKER'
boot=$1
exec </dev/null > "$boot/report" 2>&1
sh "$boot/runner.sh" "$2" panel "$boot" "$3"
status=$?
printf '%s\\n' "$status" > "$boot/status.tmp"
mv "$boot/status.tmp" "$boot/status"
sleep 30
rm -rf -- "$boot"
REALITY_PANEL_WORKER
        : > "$boot/report"
        trap '' HUP
        start-stop-daemon -S -b -m -p "$boot/pid" -x /bin/sh -- "$boot/worker.sh" "$boot" "$1" "$4"
        trap - EXIT
        next=1
        emit_report() {
            end=$(wc -l < "$boot/report")
            if [ "$end" -ge "$next" ]; then
                sed -n "$next,$end"'p' "$boot/report"
                next=$((end + 1))
            fi
        }
        remaining=1100
        while [ ! -s "$boot/status" ] && [ "$remaining" -gt 0 ]; do
            emit_report
            sleep 1
            remaining=$((remaining - 1))
        done
        [ -s "$boot/status" ] || exit 1
        emit_report
        exit "$(cat "$boot/status")"
    `;
} else {
    archive = spawnSync('tar.exe', ['-cf', '-', '-C', feed, '--', ...files], archiveOptions);
}
if (archive.status !== 0 || !archive.stdout?.length) throw new Error('packaging archive failed');

const mode = installPreview ? 'install-preview' : upgradePreview ? 'upgrade-preview' : 'cli';
const command = `sh -c '${remoteScript.replaceAll("'", "'\\''")}' sh ${port} ${mode} - ${release || upgradeFrom || '-'}`;
const remote = spawn('ssh', [
    '-F', 'none', '-T', '-l', 'root', '-o', 'StrictHostKeyChecking=yes',
    '-o', 'UpdateHostKeys=no', '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=8',
    '-o', 'ServerAliveInterval=5', '-o', 'ServerAliveCountMax=3',
    '-o', 'PreferredAuthentications=password', '-o', 'NumberOfPasswordPrompts=1', host, command,
], {
    stdio: ['pipe', 'pipe', 'inherit'], timeout: panel ? 1050000 : lifecycle ? 360000 : 180000,
    windowsHide: true, env: { ...process.env, SSH_ASKPASS_REQUIRE: 'never' },
});
const progressFile = new URL('../out/flint-package-panel-progress.json', import.meta.url);
function writeProgress(stage) {
    if (panel) writeFileSync(progressFile, JSON.stringify({ time: new Date().toISOString(), stage }) + '\n');
}
writeProgress('connecting');
const exited = new Promise((ok) => remote.once('close', ok).once('error', () => ok(null)));
remote.stdin.on('error', () => {});
remote.stdin.end(archive.stdout);
const lines = [];
for await (const line of createInterface({ input: remote.stdout, crlfDelay: Infinity })) {
    if (!/^(PASS |ERROR |STAGE |REALITY_PACKAGE_PREFLIGHT_)[a-zA-Z0-9_-]+$/.test(line)) continue;
    lines.push(line);
    if (line.startsWith('STAGE ')) {
        writeProgress(line.slice(6));
        console.log(line);
    }
}
const status = await exited;
const checks = lines.flatMap((line) => /^PASS ([a-z0-9-]+)$/.exec(line)?.[1] ?? []);
const failure = lines.flatMap((line) => /^ERROR ([a-z0-9-]+)$/.exec(line)?.[1] ?? [])[0];
const passed = status === 0 && lines.includes('REALITY_PACKAGE_PREFLIGHT_END') &&
    checks.length === (upgradePreview ? 8 : panel || installPreview ? 7 : lifecycle ? 6 : 5);
const report = { time: new Date().toISOString(), passed, checks, ...(passed ? {} : { failure: failure ?? 'ssh-incomplete' }) };
const reportFile = upgradePreview ? '../out/flint-preview-upgrade.json' : installPreview ? '../out/flint-preview-install.json' : panel ? '../out/flint-package-panel.json'
    : lifecycle ? '../out/flint-package-lifecycle.json' : '../out/flint-package-preflight.json';
writeFileSync(new URL(reportFile, import.meta.url), JSON.stringify(report, null, 2) + '\n');
writeProgress(passed ? 'passed' : 'ended');
console.log(JSON.stringify(report));
if (!passed) process.exitCode = 1;
