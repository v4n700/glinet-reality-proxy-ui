import { spawnSync } from 'node:child_process';
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { isIP } from 'node:net';
import process from 'node:process';
import { fileURLToPath } from 'node:url';

const usage = 'node audit/run.mjs [--interactive] [--dashboard | --routes | --native-ui | --preview-rpc | --preview-connect [--youtube] | --opkg-channel [--register]] <LAN-IP> [port] [user] [identity-file]';
const argumentsList = process.argv.slice(2);
const interactive = argumentsList.includes('--interactive');
const dashboard = argumentsList.includes('--dashboard');
const routes = argumentsList.includes('--routes');
const nativeUI = argumentsList.includes('--native-ui');
const previewRPC = argumentsList.includes('--preview-rpc');
const previewConnect = argumentsList.includes('--preview-connect');
const youtube = argumentsList.includes('--youtube');
const opkgChannel = argumentsList.includes('--opkg-channel');
const register = argumentsList.includes('--register');
const [host, rawPort = '22', user = 'root', identityFile, ...extra] = argumentsList.filter(
    (argument) => !['--interactive', '--dashboard', '--routes', '--native-ui', '--preview-rpc', '--preview-connect', '--youtube', '--opkg-channel', '--register'].includes(argument),
);
const port = Number(rawPort);

if (!isIP(host ?? '') || !/^\d{1,5}$/.test(rawPort) || port < 1 || port > 65535 ||
    !/^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$/.test(user) || extra.length || (interactive && identityFile) ||
    [dashboard, routes, nativeUI, previewRPC, previewConnect, opkgChannel].filter(Boolean).length > 1 || youtube && !previewConnect || register && !opkgChannel) {
    process.stderr.write(`${usage}\n`);
    process.exit(2);
}

if (interactive && !process.stdin.isTTY) {
    process.stderr.write('Run interactive mode from a local PowerShell or terminal window.\n');
    process.exit(2);
}

const audit = opkgChannel
    ? {
        script: './opkg-channel.sh', report: register ? 'opkg-channel-registration.txt' : 'opkg-channel-audit.txt', marker: 'OPKG_CHANNEL',
        sections: ['[status]', '[feed]'],
    }
    : previewConnect
    ? {
        script: './preview-connect.sh', report: youtube ? 'preview-youtube-audit.txt' : 'preview-connect-audit.txt', marker: 'PREVIEW_CONNECT',
        sections: ['[runtime]', '[config]', '[https]'],
    }
    : previewRPC
    ? {
        script: './preview-rpc.sh', report: 'preview-rpc-audit.txt', marker: 'PREVIEW_RPC',
        sections: ['[package]', '[requests]', '[log_classes]'],
    }
    : nativeUI
    ? {
        script: './native-ui.sh', report: 'native-ui-ssh-audit.txt', marker: 'NATIVE_UI',
        sections: ['[firmware]', '[native_ui_packages]', '[native_asset_fingerprints]'],
    }
    : routes
    ? {
        script: './route-source.sh', report: 'route-source-audit.txt', marker: 'ROUTES',
        sections: ['[route_sources]'],
    }
    : dashboard
    ? {
        script: './dashboard-audit.sh', report: 'dashboard-audit.txt', marker: 'DASHBOARD',
        sections: ['[package_files]', '[dashboard_tokens]', '[firewall_shape]', '[dns_and_policy_shape]'],
    }
    : {
        script: './router-audit.sh', report: 'router-audit.txt', marker: 'AUDIT',
        sections: ['[system]', '[packages]', '[policy_and_services]', '[routing]', '[firewall]', '[web_integration]'],
    };
const script = readFileSync(new URL(audit.script, import.meta.url), 'utf8').replace(/\r\n/g, '\n');
const args = [
    '-F', 'none', '-T', '-p', String(port), '-l', user,
    '-o', 'StrictHostKeyChecking=yes', '-o', 'UpdateHostKeys=no',
    '-o', 'ClearAllForwardings=yes', '-o', 'ConnectTimeout=8',
];

if (interactive) {
    args.push('-o', 'PreferredAuthentications=password', '-o', 'NumberOfPasswordPrompts=1');
} else {
    args.push('-o', 'BatchMode=yes', '-o', 'PreferredAuthentications=publickey');
}

if (identityFile) {
    args.push('-o', 'IdentitiesOnly=yes', '-i', identityFile);
}

// Keep stdin attached to the Windows terminal for OpenSSH's password prompt.
const remoteCommand = (interactive ? `sh -c '${script.replaceAll("'", "'\\''")}' sh` : 'sh -s --') + (youtube ? ' youtube' : register ? ' register' : '');
const result = spawnSync('ssh', [...args, host, remoteCommand], {
    encoding: 'utf8',
    timeout: interactive ? 180_000 : previewConnect || opkgChannel ? 95_000 : 45_000,
    maxBuffer: 1024 * 1024,
    windowsHide: true,
    ...(interactive
        ? { stdio: ['inherit', 'pipe', 'inherit'], env: { ...process.env, SSH_ASKPASS_REQUIRE: 'never' } }
        : { input: script }),
});

const errors = [
    [/Host key verification failed|REMOTE HOST IDENTIFICATION HAS CHANGED|No [A-Z0-9-]+ host key is known/i,
        'The router host key is missing or has changed. Verify its fingerprint locally before connecting.'],
    [/Permission denied/i, 'SSH rejected key authentication for this user.'],
    [/Connection refused|Connection timed out|No route to host|Network is unreachable/i,
        'The router SSH port is unreachable from this machine.'],
];

if (result.error || result.status !== 0) {
    const message = errors.find(([pattern]) => pattern.test(result.stderr ?? ''))?.[1];
    process.stderr.write(`${message ?? `SSH audit did not finish (${result.error?.code ?? result.status ?? 'unknown'}).`}\n`);
    process.exit(1);
}

const lines = result.stdout.split(/\r?\n/);
const start = lines.indexOf(`GLINET_REALITY_${audit.marker}_V1`);
const end = lines.lastIndexOf(`GLINET_REALITY_${audit.marker}_END`);

if (start < 0 || end <= start || audit.sections.some((section) => !lines.slice(start + 1, end).includes(section))) {
    process.stderr.write('The router did not return a complete audit report.\n');
    process.exit(1);
}

const report = `${lines.slice(start, end + 1).join('\n')}\n`;
if (interactive) {
    const output = new URL('../out/', import.meta.url);
    const reportFile = new URL(audit.report, output);
    mkdirSync(output, { recursive: true });
    writeFileSync(reportFile, report, { mode: 0o600 });
    process.stdout.write(`Audit saved to ${fileURLToPath(reportFile)}\n`);
} else {
    process.stdout.write(report);
}
