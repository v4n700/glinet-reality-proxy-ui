import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

export function dpapi(operation, input) {
    const helper = fileURLToPath(new URL('../safety/dpapi.ps1', import.meta.url));
    const result = spawnSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-File', helper, operation], {
        input, timeout: 30000, maxBuffer: 64 * 1024 * 1024, windowsHide: true,
    });
    if (result.status !== 0 || !result.stdout?.length) throw new Error(`Windows DPAPI ${operation} failed.`);
    return result.stdout;
}
