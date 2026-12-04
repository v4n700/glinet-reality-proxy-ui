import assert from 'node:assert/strict';
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { resolve, sep } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { gunzipSync } from 'node:zlib';

const [assetDirectory, playwrightModule, chromeExecutable, packagedView] = process.argv.slice(2);
if (!assetDirectory) {
    throw new Error('Usage: node audit/test-native-ui.mjs <extracted-firmware-www> [playwright-module] [chrome-executable] [packaged-view.js.gz]');
}
const { chromium } = await import(playwrightModule
    ? pathToFileURL(resolve(playwrightModule)).href
    : 'playwright-core');
const project = fileURLToPath(new URL('../', import.meta.url));
const pluginView = packagedView ? gunzipSync(await readFile(packagedView)) : await readFile(resolve(project, 'oui/view.js'));
const rpcObject = /\bconst rpcObject = '(glinet-reality(?:-[0-9a-f]{16})?)';/.exec(pluginView.toString('utf8'))?.[1];
assert(rpcObject && (!packagedView || rpcObject !== 'glinet-reality'));
const assets = resolve(assetDirectory);
const output = resolve(project, 'out/native-ui-audit/visual');
const origin = 'http://flint-ui.test';
const contentTypes = {
    html: 'text/html', js: 'application/javascript', css: 'text/css', json: 'application/json',
    woff: 'font/woff', woff2: 'font/woff2', ttf: 'font/ttf', svg: 'image/svg+xml', ico: 'image/x-icon',
};
const fixtureUrl = 'https://provider.example/subscription/fixture';
const profileId = 'a'.repeat(64);
const secondProfileId = 'b'.repeat(64);
const unsafeProfileId = 'c'.repeat(64);
const profileName = '<img src=x onerror=alert(1)> Test';
let entry;
let saved;
let plan = { revision: 0, profiles: [], source: { mode: 'all' }, lists: [] };
let tunnelRun;
let stockConflict = false;
let failRefresh = false;
const actions = [];

function fixtureRpc(payload) {
    if (!Array.isArray(payload.params)) return {};
    const [session, object, action, params] = payload.params;
    if (object === 'ui' && action === 'get_lang') return { lang: 'en' };
    if (object === 'clients' && action === 'get_list') {
        return { clients: [{ alias: 'Fixture television', mac: '02:00:00:00:00:10', online: true }] };
    }
    if (object === 'vpn-client') {
        assert.equal(action, 'get_tunnel');
        return { tunnels: [{ to: { type: 'domain', domain_list: 'stock.example.net' } }] };
    }
    if (object !== rpcObject) return {};
    assert.equal(session, '');
    actions.push(action);
    if (action === 'tunnel_plan') return { plan, run: tunnelRun };
    if (action === 'tunnel_status') return { run: tunnelRun };
    if (action === 'start_tunnel') {
        assert.equal(params.revision, plan.revision);
        tunnelRun = stockConflict
            ? { state: 'error', revision: params.revision, error: 'stock-vpn-active' }
            : { state: 'connecting', revision: params.revision };
        return { run: tunnelRun };
    }
    if (action === 'stop_tunnel') {
        assert.equal(tunnelRun.state, 'blocked');
        tunnelRun = { state: 'stopping', revision: plan.revision };
        return { run: tunnelRun };
    }
    if (action === 'save_tunnel_plan') {
        assert.equal(params.plan.revision, plan.revision);
        plan = { ...params.plan, revision: plan.revision + 1 };
        return { plan };
    }
    if (action === 'check_tunnel') {
        return { update: { state: 'tunnel-config-valid', tunnel: {
            revision: plan.revision, profiles: plan.profiles.length, mode: plan.source.mode, devices: plan.source.devices?.length || 0,
            lists: 2, domains: 2, ipv4: 1, ipv6: 0,
            attempts: plan.profiles.map((_, index) => ({ priority: index + 1, state: 'checked' })),
        } } };
    }
    if (action === 'list') return { entries: entry ? [entry] : [] };
    if (action === 'configure') {
        saved = params;
        const { source, ...settings } = params;
        entry = {
            ...entry, ...settings, state: 'status', enabled: entry?.enabled ?? true,
            activeProfiles: entry?.activeProfiles ?? 0,
            previousProfiles: entry?.previousProfiles ?? 0,
        };
        return { update: { state: 'configured' } };
    }
    if (action === 'refresh') {
        if (failRefresh) {
            entry.error = 'fetch-failed';
            return { error: 'fetch-failed' };
        }
        entry.error = '';
        entry.previousProfiles = entry.activeProfiles;
        entry.activeProfiles = 3;
        entry.lastSuccess = '2026-01-03T10:00:00Z';
        return { update: { state: 'updated' } };
    }
    if (action === 'profiles') {
        const nodes = [
            { id: profileId, name: 'Helsinki', country: 'FI', host: 'fi.example.net', port: 443 },
            { id: secondProfileId, name: 'Stockholm', country: 'SE', host: 'se.example.net', port: 443 },
        ];
        if (entry.activeProfiles === 3) nodes.push({ id: unsafeProfileId, name: profileName });
        return { profiles: { nodes, offset: 0, limit: 25, total: nodes.length } };
    }
    if (action === 'set_enabled') {
        entry.enabled = params.enabled;
        return { update: {} };
    }
    if (action === 'rollback') {
        [entry.activeProfiles, entry.previousProfiles] = [entry.previousProfiles, entry.activeProfiles];
        return { update: { state: 'rolled-back' } };
    }
    if (action === 'remove') {
        entry = undefined;
        return { update: { state: 'removed' } };
    }
    return { error: 'operation-failed' };
}

async function securelyReadAsset(pathname) {
    const file = resolve(assets, '.' + pathname);
    if (!file.startsWith(assets + sep)) return null;
    try {
        return await readFile(file);
    } catch (error) {
        if (error.code !== 'ENOENT') throw error;
        if (!/\.(?:js|css|ico)$/.test(pathname)) return null;
        try {
            return gunzipSync(await readFile(file + '.gz'));
        } catch (compressedError) {
            if (compressedError.code !== 'ENOENT') throw compressedError;
            return null;
        }
    }
}

async function serveFixture(route) {
    const request = route.request();
    const url = new URL(request.url());
    if (url.origin !== origin) return route.abort();
    if (url.pathname === '/rpc' && request.method() === 'POST') {
        const payload = request.postDataJSON();
        return route.fulfill({ json: { jsonrpc: '2.0', id: payload.id, result: fixtureRpc(payload) } });
    }
    const pathname = url.pathname === '/' ? '/gl_home.html' : url.pathname;
    const contentType = contentTypes[pathname.split('.').at(-1)];
    if (!contentType) return route.fulfill({ status: 404 });
    const body = pathname === '/views/gl-sdk4-ui-glinet-reality.common.js' ? pluginView
        : pathname === '/views/glinet-reality.css' ? await readFile(resolve(project, 'oui/view.css'))
            : await securelyReadAsset(pathname);
    if (!body) return route.fulfill({ status: 404 });
    return route.fulfill({ body, contentType });
}

const browser = await chromium.launch({ executablePath: chromeExecutable, headless: true });
try {
    const page = await browser.newPage({ locale: 'en-US', viewport: { width: 1280, height: 850 }, deviceScaleFactor: 1 });
    page.setDefaultTimeout(7500);
    const errors = [];
    page.on('pageerror', (error) => { errors.push(error.message); });
    await page.route('**/*', serveFixture);
    await page.goto(origin);
    await page.waitForFunction(() => Boolean(document.querySelector('#app')?.__vue__));
    await page.evaluate(async () => {
        const runtimeApp = document.querySelector('#app').__vue__;
        const Vue = runtimeApp.$options._base;
        const theme = document.createElement('link');
        theme.rel = 'stylesheet';
        theme.href = '/theme/default/index.css';
        await new Promise((ok, fail) => {
            theme.onload = ok;
            theme.onerror = fail;
            document.head.appendChild(theme);
        });
        const response = await fetch('/views/gl-sdk4-ui-glinet-reality.common.js');
        const view = (0, eval)(await response.text());
        const mount = document.createElement('div');
        document.body.appendChild(mount);
        new Vue({
            parent: runtimeApp,
            data: () => ({ referenceOpen: false, pluginVisible: true, order: ['Profile A', 'Profile B'] }),
            render(h) {
                return h('div', { attrs: { id: 'flint-ui-test' } }, [
                    this.referenceOpen ? h('gl-drawer', { attrs: { visible: true, title: 'Add subscription', 'show-close': true } }, [
                        h('div', { attrs: { id: 'stock-probe' }, style: { background: 'var(--background-title)', padding: '20px' } }, [
                            h('gl-button', { props: { type: 'primary' } }, 'Save'),
                            h('GlDraggableSort', {
                                props: { list: this.order, tag: 'ul' },
                                on: { change: (order) => { this.order = order; } },
                            }, this.order.map((name) => h('li', {
                                key: name, class: 'sort-handle', style: { padding: '8px' },
                            }, name))),
                        ]),
                    ]) : null,
                    this.pluginVisible ? h(view) : null,
                ]);
            },
        }).$mount(mount);
    });

    assert.equal(await page.evaluate(() => document.querySelector('#app').__vue__.$options._base.version), '2.7.16');
    const changePage = (name) => page.locator('.gr-page-switch').getByText(name, { exact: true }).click();
    await changePage('Subscriptions');
    await page.getByText('Add a subscription to load REALITY profiles.').waitFor();
    const sample = async (locator) => {
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        await locator.scrollIntoViewIfNeeded();
        await page.mouse.move(0, 0);
        const image = await locator.screenshot({ animations: 'disabled', scale: 'css' });
        const metrics = await locator.evaluate((element) => {
            const css = getComputedStyle(element);
            const { x, y, width, height } = element.getBoundingClientRect();
            return { x, y, width, height, props: Object.fromEntries([
                'fontFamily', 'fontSize', 'fontWeight', 'lineHeight', 'letterSpacing', 'color',
                'backgroundColor', 'border', 'borderRadius', 'padding', 'boxShadow', 'textRendering',
            ].map((key) => [key, css[key]])) };
        });
        return { metrics, image };
    };
    await page.getByRole('button', { name: 'Add subscription' }).click();
    const drawer = page.getByRole('dialog', { name: 'Add subscription' });
    await drawer.waitFor();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    const actualHeader = await sample(drawer.locator('.el-drawer__header'));
    const saveButton = drawer.getByRole('button', { name: 'Save', exact: true });
    assert(await saveButton.evaluate((element) => element.classList.contains('gl-btn')));
    const actualButton = await sample(saveButton);
    await drawer.getByRole('button', { name: 'Cancel', exact: true }).click();
    await drawer.waitFor({ state: 'hidden' });

    await page.evaluate(() => { document.querySelector('#flint-ui-test').__vue__.referenceOpen = true; });
    const reference = page.locator('#stock-probe .gl-btn');
    await reference.waitFor();
    const referenceHeader = await sample(drawer.locator('.el-drawer__header'));
    const items = page.locator('#stock-probe .sort-handle');
    await items.nth(0).dragTo(items.nth(1), { targetPosition: { x: 25, y: 29 } });
    assert.deepEqual(await items.allTextContents(), ['Profile B', 'Profile A']);
    await reference.evaluate((button, target) => {
        const position = button.getBoundingClientRect();
        const probe = button.parentElement;
        // Compare at the same viewport coordinates so text uses the same subpixel phase.
        probe.style.position = 'relative';
        probe.style.left = `${target.x - position.x}px`;
        probe.style.top = `${target.y - position.y}px`;
    }, actualButton.metrics);
    const referenceButton = await sample(reference);
    await page.evaluate(() => { document.querySelector('#flint-ui-test').__vue__.referenceOpen = false; });
    await drawer.waitFor({ state: 'hidden' });

    for (const [component, baseline, actual] of [
        ['drawer-header', referenceHeader, actualHeader],
        ['primary-button', referenceButton, actualButton],
    ]) {
        const comparison = await page.evaluate(async ({ ref, screenshot }) => {
            async function decode(data) {
                const image = new Image();
                image.src = 'data:image/png;base64,' + data;
                await image.decode();
                const canvas = document.createElement('canvas');
                canvas.width = image.width;
                canvas.height = image.height;
                const context = canvas.getContext('2d');
                context.drawImage(image, 0, 0);
                return { canvas, context, pixels: context.getImageData(0, 0, image.width, image.height) };
            }
            const a = await decode(ref);
            const b = await decode(screenshot);
            if (a.canvas.width !== b.canvas.width || a.canvas.height !== b.canvas.height) {
                return { ratio: 1, image: null, unequalDimensions: true };
            }
            const diff = a.context.createImageData(a.pixels);
            let changed = 0;
            for (let i = 0; i < diff.data.length; i += 4) {
                const different = [0, 1, 2, 3].some((channel) => a.pixels.data[i + channel] !== b.pixels.data[i + channel]);
                changed += Number(different);
                diff.data.set(different ? [222, 42, 64, 255] : [230, 230, 230, 255], i);
            }
            a.context.putImageData(diff, 0, 0);
            return { ratio: changed / (diff.data.length / 4), image: a.canvas.toDataURL('image/png').split(',')[1] };
        }, { ref: baseline.image.toString('base64'), screenshot: actual.image.toString('base64') });

        const metricDiff = Object.fromEntries(Object.keys(baseline.metrics.props)
            .filter((key) => baseline.metrics.props[key] !== actual.metrics.props[key])
            .map((key) => [key, { reference: baseline.metrics.props[key], actual: actual.metrics.props[key] }]));
        const delta = { width: actual.metrics.width - baseline.metrics.width, height: actual.metrics.height - baseline.metrics.height };
        const folder = resolve(output, component);
        await mkdir(folder, { recursive: true });
        await Promise.all([
            writeFile(resolve(folder, 'reference.png'), baseline.image),
            writeFile(resolve(folder, 'actual.png'), actual.image),
            ...(comparison.image ? [writeFile(resolve(folder, 'diff.png'), Buffer.from(comparison.image, 'base64'))] : []),
            writeFile(resolve(folder, 'computed-style-diff.json'), JSON.stringify({
                firmware: '4.11.3', theme: 'default', locale: 'en-US', browser: browser.version(), viewport: page.viewportSize(),
                dpr: 1, zoom: 1, reference: 'stock OUI component from firmware image', ratio: comparison.ratio, delta, metricDiff,
            }, null, 2) + '\n'),
        ]);
        assert.deepEqual(metricDiff, {});
        assert(Math.abs(delta.width) <= 1 && Math.abs(delta.height) <= 1, component + ' geometry');
        assert(comparison.ratio <= 0.005, component + ' pixel ratio ' + comparison.ratio);
    }

    await page.getByRole('button', { name: 'Add subscription' }).click();
    await drawer.waitFor();
    await saveButton.click();
    assert(!actions.includes('configure'));
    await drawer.locator('#gr-id').fill('provider-fixture');
    await drawer.locator('#gr-source').fill(fixtureUrl);
    await saveButton.click();
    await drawer.waitFor({ state: 'hidden' });
    await page.getByText('Subscription saved.', { exact: true }).waitFor();
    assert.equal(saved.source, fixtureUrl);
    await page.getByRole('button', { name: 'Update now' }).click();
    await page.getByText('Server list updated.', { exact: true }).waitFor();
    await page.getByRole('button', { name: 'Servers', exact: true }).click();
    await page.getByText(profileName, { exact: true }).waitFor();
    assert.equal(await page.locator('.gr-servers img').count(), 0);
    await page.locator('.gr-servers li').filter({ hasText: profileName })
        .getByRole('button', { name: 'Exclude', exact: true }).click();
    const editing = page.getByRole('dialog', { name: 'Subscription settings' });
    await editing.waitFor();
    await editing.getByText('Filters and order', { exact: true }).click();
    assert.equal(await editing.locator('#gr-exclude').inputValue(), unsafeProfileId);
    assert.equal(await editing.locator('#gr-source').inputValue(), '');
    await editing.getByRole('button', { name: 'Save', exact: true }).click();
    await editing.waitFor({ state: 'hidden' });
    assert.deepEqual(saved.exclude, [unsafeProfileId]);
    assert.equal(saved.source, '');
    await page.getByRole('button', { name: 'Pause', exact: true }).click();
    await page.getByText('Updates paused', { exact: true }).waitFor();
    assert(await page.getByRole('button', { name: 'Update now' }).isDisabled());
    await page.getByRole('button', { name: 'Enable', exact: true }).click();
    await page.getByText('Updates enabled', { exact: true }).waitFor();
    failRefresh = true;
    await page.getByRole('button', { name: 'Update now' }).click();
    await page.getByRole('alert').getByText('Could not download the list over HTTPS.').waitFor();
    await page.getByRole('button', { name: 'Servers', exact: true }).click();
    await page.getByText(profileName, { exact: true }).waitFor();
    entry.previousProfiles = 2;
    await page.getByRole('button', { name: 'Reload status' }).click();
    await page.getByRole('button', { name: 'Restore list' }).click();
    await page.getByText('Previous list restored.', { exact: true }).waitFor();
    assert.equal(entry.activeProfiles, 2);

    await changePage('Tunnel');
    await page.getByRole('button', { name: 'Configure tunnel' }).click();
    const wizard = page.getByRole('dialog', { name: 'Tunnel settings' });
    await wizard.waitFor();
    await wizard.getByText('Helsinki', { exact: true }).click();
    await wizard.getByText('Stockholm', { exact: true }).click();
    const selected = wizard.locator('.gr-wizard-order > li');
    await selected.nth(0).dragTo(selected.nth(1), { targetPosition: { x: 8, y: 30 } });
    await page.waitForFunction(() => document.querySelector('.gr-wizard-order li')?.textContent.includes('Stockholm'));
    const wizardOutput = resolve(output, 'tunnel-plan');
    await mkdir(wizardOutput, { recursive: true });
    await wizard.screenshot({ path: resolve(wizardOutput, 'use.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Next', exact: true }).click();
    await wizard.getByText('Select devices', { exact: true }).click();
    await wizard.getByText('Fixture television', { exact: true }).click();
    await wizard.getByText('Exclude devices', { exact: true }).click();
    assert.equal(await wizard.locator('.gl-chexbox-item.is-check').count(), 0);
    await wizard.getByText('Fixture television', { exact: true }).click();
    await wizard.screenshot({ path: resolve(wizardOutput, 'from.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Next', exact: true }).click();
    await wizard.getByRole('button', { name: 'Add list' }).click();
    await wizard.getByLabel('List name').fill('Video');
    await wizard.getByLabel('Domains, IP addresses, or CIDR ranges. One entry per line.').fill('video.example.net\n203.0.113.0/24');
    await wizard.getByRole('button', { name: 'Copy list from VPN Dashboard' }).click();
    await page.waitForFunction(() => Array.from(document.querySelectorAll('.gr-destination-list input')).some((input) => input.value === 'VPN Dashboard destinations'));
    await wizard.screenshot({ path: resolve(wizardOutput, 'to.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Save settings' }).click();
    await page.getByText('Tunnel configuration saved.', { exact: true }).waitFor();
    assert.deepEqual(plan.profiles.map(({ id }) => id), [secondProfileId, profileId]);
    assert.deepEqual(plan.source, { mode: 'exclude', devices: ['02:00:00:00:00:10'] });
    assert.deepEqual(plan.lists, [
        { name: 'Video', enabled: true, destinations: 'video.example.net\n203.0.113.0/24' },
        { name: 'VPN Dashboard destinations', enabled: true, destinations: 'stock.example.net' },
    ]);
    await page.getByRole('button', { name: 'Check configuration', exact: true }).click();
    await page.getByText('Xray accepted all selected configurations.', { exact: true }).waitFor();
    await page.getByText('Profile 2 · Accepted by Xray', { exact: true }).waitFor();
    await page.locator('.gr-tunnel').screenshot({ path: resolve(wizardOutput, 'check.png'), animations: 'disabled' });
    await page.getByRole('button', { name: 'To · 2', exact: true }).click();
    await wizard.getByLabel('List name').first().fill('Unsaved');
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    await page.getByRole('button', { name: 'To · 2', exact: true }).click();
    assert.equal(await wizard.getByLabel('List name').first().inputValue(), 'Video');
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    await page.setViewportSize({ width: 390, height: 850 });
    await page.getByRole('button', { name: 'From · Exclude devices', exact: true }).click();
    await wizard.waitFor();
    assert(await wizard.evaluate((element) => element.scrollWidth <= element.clientWidth));
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    await changePage('Subscriptions');
    assert.equal(await page.getByRole('button', { name: 'Connect', exact: true }).count(), 0);

    await page.setViewportSize({ width: 1200, height: 900 });
    tunnelRun = { state: 'stopped' };
    await changePage('Tunnel');
    const connect = page.getByRole('button', { name: 'Connect', exact: true });
    const disconnect = page.getByRole('button', { name: 'Disconnect', exact: true });
    stockConflict = true;
    await connect.click();
    await page.getByText('Disconnect the active tunnel in VPN Dashboard before starting REALITY.').waitFor();
    stockConflict = false;
    tunnelRun = { state: 'stopped' };
    await page.getByText('Disconnected', { exact: true }).waitFor();
    await connect.click();
    await page.getByText('Connecting…', { exact: true }).waitFor();
    tunnelRun = { state: 'connected', revision: plan.revision, priority: 2 };
    await page.getByText('Connected · Profile 2', { exact: true }).waitFor();
    await page.locator('.gr-tunnel').screenshot({ path: resolve(wizardOutput, 'run-connected.png'), animations: 'disabled' });
    tunnelRun = { state: 'blocked', revision: plan.revision, priority: 2, error: 'tunnel-interrupted' };
    await page.getByText('Protected traffic is blocked.', { exact: true }).waitFor();
    await disconnect.click();
    await page.getByText('Disconnecting…', { exact: true }).waitFor();
    tunnelRun = { state: 'stopped' };
    await page.getByText('Disconnected', { exact: true }).waitFor();
    await changePage('Subscriptions');

    await page.setViewportSize({ width: 390, height: 850 });
    await page.getByRole('button', { name: 'Add subscription' }).click();
    await drawer.waitFor();
    await page.waitForFunction(() => {
        const element = document.querySelector('.el-drawer__open [role="dialog"]');
        return element && element.getBoundingClientRect().width <= innerWidth;
    });
    await drawer.locator('#gr-source').fill(fixtureUrl);
    await page.keyboard.press('Escape');
    await drawer.waitFor({ state: 'hidden' });
    await page.getByRole('button', { name: 'Add subscription' }).click();
    await drawer.waitFor();
    assert.equal(await drawer.locator('#gr-source').inputValue(), '');
    await drawer.getByRole('button', { name: 'Cancel', exact: true }).click();
    await drawer.waitFor({ state: 'hidden' });
    page.once('dialog', (dialog) => dialog.accept());
    await page.getByRole('button', { name: 'Remove', exact: true }).click();
    await page.getByText('Add a subscription to load REALITY profiles.').waitFor();

    const callsBeforeIncompatibleUI = actions.length;
    await page.evaluate(async () => {
        const fixture = document.querySelector('#flint-ui-test').__vue__;
        fixture.pluginVisible = false;
        await fixture.$nextTick();
        delete fixture.$options._base.options.components['gl-drawer'];
        fixture.pluginVisible = true;
    });
    await page.getByRole('alert').getByText('Compatible GL.iNet admin controls are unavailable on this firmware.').waitFor();
    assert.equal(actions.length, callsBeforeIncompatibleUI);
    assert.deepEqual(errors, []);
    console.log('PASS: native components, subscriptions, Use/From/To and tunnel lifecycle UI on the 4.11.3 runtime');
} finally {
    await browser.close();
}
