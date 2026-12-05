import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { readFileSync, readdirSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { gunzipSync } from 'node:zlib';

const hash = (data) => createHash('sha256').update(data).digest('hex');
const sha256 = /^[a-f0-9]{64}$/;
const packageFiles = {
    'glinet-reality-plugin': './usr/libexec/glinet-reality/reality-subscriptions',
    'glinet-reality-xray': './usr/libexec/glinet-reality/xray',
};
const inputPaths = ['manager', 'oui', 'routing', 'packaging', 'LICENSE', 'THIRD_PARTY_NOTICES.md',
    'lab/core-assets.json', 'lab/flint-lan-policy-lease.sh', 'lab/flint-lease-clock.sh'];

function sourceInputs() {
    const files = {};
    function add(path) {
        files[path] = hash(readFileSync(path));
    }
    function walk(path) {
        for (const entry of readdirSync(path, { withFileTypes: true }).sort((a, b) => a.name < b.name ? -1 : 1)) {
            const child = path + '/' + entry.name;
            if (entry.isDirectory()) walk(child);
            else if (entry.isFile()) add(child);
            else throw new Error(`Unsupported build input: ${child}`);
        }
    }
    for (const path of inputPaths) {
        if (['manager', 'oui', 'routing', 'packaging'].includes(path)) walk(path);
        else add(path);
    }
    return files;
}

function sourceRevision() {
    const git = (...args) => execFileSync('git', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
    try {
        const commit = git('rev-parse', 'HEAD');
        const checkout = resolve(git('rev-parse', '--show-toplevel')) === process.cwd();
        return { commit, clean: checkout && git('status', '--porcelain', '--untracked-files=normal', '--', ...inputPaths) === '' };
    } catch (error) {
        if (process.env.GITHUB_ACTIONS === 'true') throw error;
        return { commit: null, clean: false };
    }
}

function packagedArtifacts(feed) {
    const index = readFileSync(join(feed, 'Packages'));
    const gzip = readFileSync(join(feed, 'Packages.gz'));
    if (!gunzipSync(gzip).equals(index)) throw new Error('Compressed index differs from Packages');
    const artifacts = {};
    for (const stanza of index.toString('utf8').trim().split(/\n\s*\n/)) {
        const fields = Object.fromEntries([...stanza.matchAll(/^([\w-]+): (.*)$/gm)].map(([, key, value]) => [key, value]));
        const name = fields.Package;
        if (!Object.hasOwn(packageFiles, name) || Object.hasOwn(artifacts, name) ||
            !new RegExp(`^${name}(?:_[a-z0-9.+~_-]+)?\\.ipk$`).test(fields.Filename)) {
            throw new Error('Unexpected package in the index');
        }
        const path = join(feed, fields.Filename);
        const bytes = readFileSync(path);
        const digest = hash(bytes);
        if (digest !== fields.SHA256sum || bytes.length !== Number(fields.Size)) {
            throw new Error(`Index hash or size mismatch for ${fields.Filename}`);
        }
        const maxBuffer = 128 * 1024 * 1024;
        const archive = execFileSync('tar', ['-xzOf', fields.Filename, './data.tar.gz'], { cwd: feed, maxBuffer });
        const binary = execFileSync('tar', ['-xzOf', '-', packageFiles[name]], { input: archive, maxBuffer });
        artifacts[name] = { filename: fields.Filename, version: fields.Version, sha256: digest, binarySha256: hash(binary) };
    }
    if (Object.keys(artifacts).length !== Object.keys(packageFiles).length) throw new Error('Both IPKs are required');
    return { indexSha256: hash(index), compressedIndexSha256: hash(gzip), artifacts };
}

function write(path, data) {
    writeFileSync(path, JSON.stringify(data, null, 2) + '\n', { flag: 'wx' });
}

function main([command, directory, inputSnapshot]) {
    if (command === 'snapshot' && directory && !inputSnapshot) {
        const source = sourceRevision();
        if (process.env.GITHUB_ACTIONS === 'true' && (!source.clean || source.commit !== process.env.GITHUB_SHA)) {
            throw new Error('CI build inputs must match GITHUB_SHA');
        }
        write(directory, { ...source, inputs: sourceInputs() });
        return;
    }
    if (!directory || !['create', 'verify'].includes(command)) {
        throw new Error('Usage: provenance.mjs snapshot FILE | create FEED SNAPSHOT | verify FEED');
    }
    const manifestPath = join(directory, 'provenance.json');
    const actual = packagedArtifacts(directory);
    if (command === 'create' && inputSnapshot) {
        const source = JSON.parse(readFileSync(inputSnapshot, 'utf8'));
        if (JSON.stringify(source.inputs) !== JSON.stringify(sourceInputs())) throw new Error('Build inputs changed during packaging');
        const ci = process.env.GITHUB_ACTIONS === 'true' ? {
            repository: process.env.GITHUB_REPOSITORY,
            runId: process.env.GITHUB_RUN_ID,
            attempt: process.env.GITHUB_RUN_ATTEMPT,
            workflow: process.env.GITHUB_WORKFLOW_REF,
        } : null;
        write(manifestPath, { version: 1, source, ci, sourceDateEpoch: Number(process.env.SOURCE_DATE_EPOCH), ...actual });
        return;
    }
    if (command === 'verify' && !inputSnapshot) {
        const { version, source, indexSha256, compressedIndexSha256, artifacts } = JSON.parse(readFileSync(manifestPath, 'utf8'));
        if (version !== 1 || !source || Object.keys(source.inputs ?? {}).length === 0 ||
            !Object.values(source.inputs).every((value) => sha256.test(value)) ||
            JSON.stringify({ indexSha256, compressedIndexSha256, artifacts }) !== JSON.stringify(actual)) {
            throw new Error('The IPKs or indexes differ from their build provenance');
        }
        if (process.env.GITHUB_ACTIONS === 'true' && (!source.clean || source.commit !== process.env.GITHUB_SHA)) {
            throw new Error('Provenance commit differs from GITHUB_SHA');
        }
        return;
    }
    throw new Error('Invalid provenance arguments');
}

try {
    main(process.argv.slice(2));
} catch (error) {
    console.error(error.message);
    process.exitCode = 1;
}
