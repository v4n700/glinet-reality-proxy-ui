import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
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
const pluginCSS = await readFile(resolve(project, 'oui/view.css'));
const cssURL = /\bconst viewStylesheet = '([^']+)';/.exec(pluginView.toString('utf8'))?.[1];
assert.equal(cssURL, '/views/glinet-reality.css' + (packagedView ? '?v=' + createHash('sha256').update(pluginCSS).digest('hex').slice(0, 16) : ''));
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
let killSwitch = true;
let failOptionsSave = false;
let stockConflict = false;
let failRefresh = false;
let failProfiles = false;
let missingCheckProfile = false;
let destinationURL;
let rejectDestinationUpdate = false;
let reviewedDestinationSnapshot = 'd'.repeat(64);
const actions = [];

function fixtureRpc(payload) {
    if (!Array.isArray(payload.params)) return {};
    const [session, object, action, params] = payload.params;
    if (object === 'ui' && action === 'get_lang') return { lang: 'en' };
    if (object === 'clients' && action === 'get_list') {
        return { clients: [{ alias: 'Fixture television', mac: '02:00:00:00:00:10', online: true }] };
    }
    if (object !== rpcObject) return {};
    assert.equal(session, '');
    actions.push(action);
    if (action === 'tunnel_plan') return { plan, run: tunnelRun };
    if (action === 'tunnel_status') return { run: tunnelRun };
    if (action === 'tunnel_options') return { killSwitch };
    if (action === 'set_kill_switch') {
        if (failOptionsSave) return { error: 'storage-error' };
        assert.equal(typeof params.enabled, 'boolean');
        killSwitch = params.enabled;
        return { killSwitch };
    }
    if (action === 'start_tunnel') {
        assert.equal(params.revision, plan.revision);
        tunnelRun = stockConflict
            ? { state: 'error', revision: params.revision, error: 'stock-vpn-active' }
            : { state: 'connecting', revision: params.revision, killSwitch };
        return { run: tunnelRun };
    }
    if (action === 'stop_tunnel') {
        assert.ok(tunnelRun.state === 'blocked' || (tunnelRun.state === 'error' && tunnelRun.protectionHeld));
        tunnelRun = { state: 'stopping', revision: plan.revision };
        return { run: tunnelRun };
    }
    if (action === 'save_tunnel_plan') {
        assert.equal(params.plan.revision, plan.revision);
        if (params.destinationSnapshot) {
            assert.equal(params.plan.destinationMode, 'url');
            assert.equal(params.destinationSnapshot, reviewedDestinationSnapshot);
            if (rejectDestinationUpdate) return { error: 'destination-list-review-required' };
        }
        if (params.source) {
            assert.equal(params.plan.destinationMode, 'url');
            destinationURL = params.source;
        }
        plan = { ...params.plan, revision: plan.revision + 1 };
        if (destinationURL) plan.urlConfigured = true;
        return { plan };
    }
    if (action === 'check_destination_url') {
        assert.equal(params.source || destinationURL, 'https://destinations.example/fixture.txt');
        return { destinations: 2, destinationReview: {
            snapshot: reviewedDestinationSnapshot,
            added: destinationURL ? ['added.example'] : ['kept.example', 'removed.example'],
            ...(destinationURL ? { removed: ['removed.example'] } : {}),
        } };
    }
    if (action === 'check_tunnel') {
        return { update: { state: 'tunnel-config-valid', tunnel: {
            revision: plan.revision, profiles: plan.profiles.length, mode: plan.source.mode, devices: plan.source.devices?.length || 0,
            lists: plan.lists.length, domains: 1, ipv4: 1, ipv6: 0,
            attempts: plan.profiles.map((_, index) => missingCheckProfile && index === 0
                ? { priority: 1, state: 'unavailable', error: 'tunnel-profile-unavailable' }
                : { priority: index + 1, state: 'checked' }),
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
        if (failProfiles) return { error: 'storage-error' };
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
        : url.pathname + url.search === cssURL ? pluginCSS
            : await securelyReadAsset(pathname);
    if (!body) return route.fulfill({ status: 404 });
    return route.fulfill({ body, contentType });
}

const browser = await chromium.launch({ executablePath: chromeExecutable, headless: true, args: ['--disable-lcd-text'] });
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
    const sample = async (locator, textSelector) => {
        await page.evaluate(() => document.fonts.ready.then(() => undefined));
        await locator.scrollIntoViewIfNeeded();
        await page.mouse.move(0, 0);
        const image = await locator.screenshot({ animations: 'disabled', scale: 'css' });
        const metrics = await locator.evaluate((element, selector) => {
            const css = getComputedStyle(element);
            const text = selector ? getComputedStyle(element.querySelector(selector)) : css;
            const { x, y, width, height } = element.getBoundingClientRect();
            const typography = ['fontFamily', 'fontSize', 'fontWeight', 'lineHeight', 'letterSpacing', 'color', 'textRendering'];
            const surface = ['backgroundColor', 'border', 'borderRadius', 'padding', 'boxShadow'];
            return { x, y, width, height, props: Object.fromEntries([
                ...typography.map((key) => [key, text[key]]), ...surface.map((key) => [key, css[key]]),
            ]) };
        }, textSelector);
        return { metrics, image };
    };
    const samplePower = async (power, card) => {
        // A shorter REALITY card changes the gradient behind the transparent outer ring.
        // Use the same theme surface for both samples to measure the control itself.
        await card.evaluate((element) => { element.style.background = 'var(--background-header)'; });
        try {
            return await sample(power, '.icon-power-switch');
        } finally {
            await card.evaluate((element) => { element.style.removeProperty('background'); });
        }
    };
    const samplePixelAligned = async (locator) => {
        // The extra radio changes the flex row's subpixel placement. Snap both
        // controls to whole CSS pixels to compare the painted native borders.
        await locator.evaluate((element) => {
            const { x, y } = element.getBoundingClientRect();
            element.style.position = 'relative';
            element.style.left = `${Math.round(x) - x}px`;
            element.style.top = `${Math.round(y) - y}px`;
            element.style.transform = 'translateZ(0)';
        });
        try {
            return await sample(locator);
        } finally {
            await locator.evaluate((element) => {
                for (const property of ['position', 'left', 'top', 'transform']) element.style.removeProperty(property);
            });
        }
    };
    await page.getByRole('button', { name: 'Add subscription' }).click();
    const drawer = page.getByRole('dialog', { name: 'Add subscription' });
    await drawer.waitFor();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    const actualHeader = await sample(drawer.locator('.el-drawer__header'));
    const saveButton = drawer.getByRole('button', { name: 'Save', exact: true });
    assert(await saveButton.evaluate((element) => element.classList.contains('gl-btn')));
    assert(await saveButton.evaluate((element) => element.closest('.drawer-footer') && element.form?.id === 'gr-subscription-form'));
    assert(await drawer.locator('#gr-subscription-form').evaluate((element) => element.parentElement.classList.contains('drawer-body')));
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

    const compareVisual = async (component, baseline, actual, referenceSource = 'stock OUI component from firmware image', exact = true) => {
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
                dpr: 1, zoom: 1, lcdText: false, reference: referenceSource, ratio: comparison.ratio, delta, metricDiff,
            }, null, 2) + '\n'),
        ]);
        if (exact) {
            assert.deepEqual(metricDiff, {}, component + ' computed styles');
            assert(Math.abs(delta.width) <= 1 && Math.abs(delta.height) <= 1, component + ' geometry');
            assert(comparison.ratio <= 0.005, component + ' pixel ratio ' + comparison.ratio);
        }
        return comparison.ratio;
    };
    await compareVisual('drawer-header', referenceHeader, actualHeader);
    await compareVisual('primary-button', referenceButton, actualButton);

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
    const serversToggle = page.getByRole('button', { name: 'Servers', exact: true });
    assert.equal(await serversToggle.getAttribute('aria-expanded'), 'false');
    assert(await page.locator('.gr-entry .gr-actions').first().evaluate((element) =>
        element.nextElementSibling?.classList.contains('gl-collapse-wrapper')));
    await serversToggle.press('Enter');
    await page.getByText(profileName, { exact: true }).waitFor();
    assert.equal(await serversToggle.getAttribute('aria-expanded'), 'true');
    await serversToggle.press('Space');
    await page.getByText(profileName, { exact: true }).waitFor({ state: 'hidden' });
    failProfiles = true;
    await serversToggle.click();
    await page.getByRole('alert').getByText('Subscription storage is unavailable.').waitFor();
    failProfiles = false;
    await page.getByRole('button', { name: 'Retry', exact: true }).click();
    await page.getByText(profileName, { exact: true }).waitFor();
    const subscriptionOutput = resolve(output, 'subscriptions');
    await mkdir(subscriptionOutput, { recursive: true });
    await page.locator('.gr-entry').screenshot({ path: resolve(subscriptionOutput, 'servers-open.png'), animations: 'disabled' });
    await serversToggle.click();
    await page.locator('.gr-entry').screenshot({ path: resolve(subscriptionOutput, 'servers-closed.png'), animations: 'disabled' });
    await serversToggle.click();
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
    const actualServersHeader = await sample(page.locator('.gr-server-section .collapse-header'));

    await changePage('Tunnel');
    const gear = page.getByRole('button', { name: 'Options', exact: true });
    await gear.click();
    const options = page.getByRole('dialog', { name: 'REALITY Tunnel Options' });
    const killSwitchControl = options.getByRole('switch', { name: 'Kill Switch' });
    const applyOptions = options.getByRole('button', { name: 'Apply', exact: true });
    await killSwitchControl.waitFor();
    assert.equal(await options.getByRole('switch').count(), 1);
    assert.equal(await killSwitchControl.getAttribute('aria-checked'), 'true');
    assert(await applyOptions.isDisabled());
    await killSwitchControl.press('Space');
    assert.equal(await killSwitchControl.getAttribute('aria-checked'), 'false');
    await options.getByText('Traffic may go out without REALITY.', { exact: false }).waitFor();
    await options.getByRole('button', { name: 'Cancel' }).click();
    await options.waitFor({ state: 'hidden' });
    assert.equal(killSwitch, true);
    await gear.click();
    await killSwitchControl.click();
    failOptionsSave = true;
    await applyOptions.click();
    await options.getByRole('alert').getByText('Tunnel settings could not be read or saved.').waitFor();
    assert.equal(killSwitch, true);
    failOptionsSave = false;
    // The native button debounces repeated clicks for 200 ms.
    await page.waitForTimeout(210);
    await applyOptions.click();
    await options.waitFor({ state: 'hidden' });
    assert.equal(killSwitch, false);
    await gear.click();
    await killSwitchControl.waitFor();
    assert.equal(await killSwitchControl.getAttribute('aria-checked'), 'false');
    await killSwitchControl.press('Enter');
    const optionsOutput = resolve(output, 'tunnel-options');
    await mkdir(optionsOutput, { recursive: true });
    await page.mouse.move(0, 0);
    await killSwitchControl.evaluate((element) => element.blur());
    await options.screenshot({ path: resolve(optionsOutput, 'options.png'), animations: 'disabled' });
    assert.equal(await killSwitchControl.getAttribute('aria-checked'), 'true');
    const actualKillSwitch = await samplePixelAligned(killSwitchControl.locator('.gl-switch'));
    await applyOptions.click();
    await options.waitFor({ state: 'hidden' });
    assert.equal(killSwitch, true);
    await page.getByRole('button', { name: 'Configure tunnel' }).click();
    const wizard = page.getByRole('dialog', { name: 'REALITY Tunnel' });
    await wizard.waitFor();
    await wizard.getByText('Helsinki', { exact: true }).click();
    await wizard.getByText('Stockholm', { exact: true }).click();
    const selected = wizard.locator('.gr-wizard-order > li');
    await wizard.getByText('Selected Profile (2)', { exact: true }).waitFor();
    await selected.nth(0).locator('.sort-handle').press('ArrowDown');
    assert.match(await selected.nth(0).innerText(), /Stockholm/);
    await selected.nth(0).locator('.sort-handle').press('ArrowDown');
    await selected.nth(0).locator('.sort-handle').dragTo(selected.nth(1), { targetPosition: { x: 8, y: 39 } });
    await page.waitForFunction(() => document.querySelector('.gr-wizard-order li')?.textContent.includes('Stockholm'));
    const wizardOutput = resolve(output, 'tunnel-plan');
    await mkdir(wizardOutput, { recursive: true });
    await wizard.screenshot({ path: resolve(wizardOutput, 'use.png'), animations: 'disabled' });
    const actualSearch = await sample(wizard.locator('.gr-wizard-catalog .search-inp-wrapper'), 'input');
    const actualProfileCard = await sample(wizard.locator('.gr-wizard-catalog .gl-chexbox-item.is-check').first());
    const actualOrderRow = await sample(selected.first(), '.gr-wizard-option > span');
    await wizard.getByRole('button', { name: 'Next', exact: true }).click();
    await wizard.getByText('Select devices', { exact: true }).click();
    await wizard.getByText('Fixture television', { exact: true }).click();
    await wizard.getByText('Exclude devices', { exact: true }).click();
    assert.equal(await wizard.locator('.gl-chexbox-item.is-check').count(), 0);
    await wizard.getByText('Fixture television', { exact: true }).click();
    await wizard.screenshot({ path: resolve(wizardOutput, 'from.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Next', exact: true }).click();
    const destinations = wizard.getByLabel('Domains, IP addresses, or CIDR ranges. One entry per line.');
    const manualRadio = wizard.getByRole('radio', { name: 'Manual', exact: true });
    const manualText = 'video.example.net\n203.0.113.0/24';
    await destinations.fill(manualText);
    await wizard.getByText('Total 2', { exact: true }).waitFor();
    const actualManualRadio = await samplePixelAligned(manualRadio);
    await wizard.screenshot({ path: resolve(wizardOutput, 'to.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await page.getByText('Tunnel configuration saved.', { exact: true }).waitFor();
    assert.deepEqual(plan.profiles.map(({ id }) => id), [secondProfileId, profileId]);
    assert.deepEqual(plan.source, { mode: 'exclude', devices: ['02:00:00:00:00:10'] });
    assert.deepEqual(plan.lists, [
        { name: 'Manual destinations', enabled: true, destinations: manualText },
    ]);
    await page.getByRole('button', { name: 'Check configuration', exact: true }).click();
    await page.getByText('2 of 2 profiles passed', { exact: true }).waitFor();
    const details = page.getByRole('button', { name: 'Check details', exact: true });
    assert.equal(await details.getAttribute('aria-expanded'), 'false');
    await details.press('Enter');
    await page.getByText('Profile 2 · Accepted by Xray', { exact: true }).waitFor();
    await page.locator('.gr-tunnel').screenshot({ path: resolve(wizardOutput, 'check.png'), animations: 'disabled' });
    await details.click();
    await page.getByText('Profile 2 · Accepted by Xray', { exact: true }).waitFor({ state: 'hidden' });
    missingCheckProfile = true;
    await page.getByRole('button', { name: 'Check configuration', exact: true }).click();
    await page.getByText('Unavailable profiles: 1', { exact: true }).waitFor();
    await page.getByRole('button', { name: 'Review profiles', exact: true }).click();
    await wizard.getByText('Selected Profile (2)', { exact: true }).waitFor();
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    const manualSummary = page.getByRole('button', { name: 'To 2 Addresses', exact: true });
    await manualSummary.click();
    await destinations.fill('draft-only.example');
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    await manualSummary.click();
    assert.equal(await destinations.inputValue(), manualText);
    const urlRadio = wizard.getByRole('radio', { name: 'Subscription URL', exact: true });
    await urlRadio.press('Space');
    const urlInput = wizard.locator('#gr-destination-url');
    await urlInput.fill('https://destinations.example/fixture.txt');
    await wizard.getByRole('button', { name: 'Detect' }).click();
    await wizard.getByText('Valid destinations: 2', { exact: true }).waitFor();
    await wizard.screenshot({ path: resolve(wizardOutput, 'to-url.png'), animations: 'disabled' });
    const actualURLRadio = await samplePixelAligned(urlRadio);
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.waitFor({ state: 'hidden' });
    assert.equal(plan.destinationMode, 'url');
    await page.getByRole('button', { name: 'To Subscription URL', exact: true }).click();
    assert.equal(await urlInput.inputValue(), '');
    await wizard.getByRole('button', { name: 'Detect' }).click();
    await wizard.getByText('Entries added (1)', { exact: true }).click();
    await wizard.getByText('added.example', { exact: true }).waitFor();
    await wizard.getByText('Entries removed (1)', { exact: true }).click();
    await wizard.getByText('removed.example', { exact: true }).waitFor();
    await wizard.screenshot({ path: resolve(wizardOutput, 'to-url-review.png'), animations: 'disabled' });
    const revisionBeforeReview = plan.revision;
    rejectDestinationUpdate = true;
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.getByText('Check the destination list again before applying the update.', { exact: true }).waitFor();
    assert.equal(plan.revision, revisionBeforeReview);
    await wizard.getByText('Entries removed (1)', { exact: true }).waitFor({ state: 'hidden' });
    rejectDestinationUpdate = false;
    reviewedDestinationSnapshot = 'e'.repeat(64);
    await wizard.getByRole('button', { name: 'Detect' }).click();
    await wizard.getByText('Entries removed (1)', { exact: true }).press('Enter');
    await wizard.getByText('removed.example', { exact: true }).waitFor();
    const applyReviewedList = wizard.getByRole('button', { name: 'Apply All Changes' });
    // The stock gl-button suppresses repeated clicks for 200 ms.
    await page.waitForFunction((button) => button.__vue__?.isUsing === false, await applyReviewedList.elementHandle());
    await applyReviewedList.click();
    await wizard.waitFor({ state: 'hidden' }).catch(async (err) => {
        const alerts = await wizard.getByRole('alert').allTextContents();
        throw new Error(`Destination review did not save at revision ${plan.revision}: ${alerts.join(', ')}`, { cause: err });
    });
    assert.equal(plan.revision, revisionBeforeReview + 1);
    await page.getByRole('button', { name: 'To Subscription URL', exact: true }).click();
    await wizard.getByRole('radio', { name: 'Primary Tunnel', exact: true }).click();
    assert.equal(await wizard.locator('textarea,input').filter({ visible: true }).count(), 0);
    await wizard.screenshot({ path: resolve(wizardOutput, 'to-primary.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.waitFor({ state: 'hidden' });
    assert.equal(plan.destinationMode, 'primary');
    await page.getByRole('button', { name: 'To Primary Tunnel', exact: true }).click();
    await wizard.getByText('All Targets', { exact: true }).click();
    assert.equal(await wizard.getByRole('radiogroup').count(), 0);
    await wizard.screenshot({ path: resolve(wizardOutput, 'to-all.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.waitFor({ state: 'hidden' });
    assert.equal(plan.allTargets, true);
    plan = { ...plan, lists: [
        { name: 'VPN Dashboard destinations', enabled: true, destinations: manualText },
        { name: 'Disabled destinations', enabled: false, destinations: 'disabled.example' },
    ] };
    await page.getByRole('button', { name: 'To All Targets', exact: true }).click();
    await wizard.getByText('Specified Domain / IP List', { exact: true }).click();
    assert.equal(await wizard.getByRole('radio', { name: 'Primary Tunnel' }).getAttribute('aria-checked'), 'true');
    await manualRadio.click();
    assert.equal(await destinations.inputValue(), manualText);
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.waitFor({ state: 'hidden' });
    assert.equal(plan.allTargets, false);
    assert.equal(plan.lists[0].name, 'VPN Dashboard destinations');
    await manualSummary.click();
    await destinations.fill('video.example.net');
    await wizard.getByRole('button', { name: 'Apply All Changes' }).click();
    await wizard.waitFor({ state: 'hidden' });
    await page.getByRole('button', { name: 'To 1 Address', exact: true }).waitFor();
    await page.setViewportSize({ width: 390, height: 850 });
    await page.getByRole('button', { name: 'From Exclude devices', exact: true }).click();
    await wizard.waitFor();
    assert(await wizard.evaluate((element) => element.scrollWidth <= element.clientWidth));
    await wizard.screenshot({ path: resolve(wizardOutput, 'from-mobile.png'), animations: 'disabled' });
    await wizard.getByRole('button', { name: 'Cancel', exact: true }).click();
    await wizard.waitFor({ state: 'hidden' });
    await gear.click();
    await killSwitchControl.waitFor();
    assert(await options.evaluate((element) => element.getBoundingClientRect().width <= innerWidth));
    await killSwitchControl.press('Escape');
    await options.waitFor({ state: 'hidden' });
    await changePage('Subscriptions');
    assert.equal(await page.getByRole('button', { name: 'Connect', exact: true }).count(), 0);

    await page.setViewportSize({ width: 1280, height: 850 });
    tunnelRun = { state: 'stopped', trialSeconds: 120 };
    await changePage('Tunnel');
    const connect = page.getByRole('button', { name: 'Connect', exact: true });
    const disconnect = page.getByRole('button', { name: 'Disconnect', exact: true });
    const trialNote = page.getByText('The trial stops automatically after 120 seconds.', { exact: true });
    await page.getByText('Disconnected', { exact: true }).waitFor();
    assert.equal(await trialNote.count(), 0);
    await page.locator('.gr-tunnel-card').screenshot({ path: resolve(wizardOutput, 'run-disconnected.png'), animations: 'disabled' });
    stockConflict = true;
    await connect.click();
    await page.getByText('Disconnect the active tunnel in VPN Dashboard before starting REALITY.').waitFor();
    stockConflict = false;
    tunnelRun = { state: 'stopped' };
    await page.getByText('Disconnected', { exact: true }).waitFor();
    await connect.click();
    await page.getByText('Connecting…', { exact: true }).waitFor();
    tunnelRun = { state: 'connected', revision: plan.revision, priority: 2, killSwitch: true, trialSeconds: 120,
        activeProfile: { subscription: 'provider-fixture', name: 'Helsinki', host: 'fi.example.net', port: 443 } };
    await page.getByText('Connected', { exact: true }).waitFor();
    assert.equal(await trialNote.count(), 0);
    await page.getByText('Profile priority 2', { exact: true }).waitFor();
    await page.locator('.gr-kill-switch-tag').getByText('Kill Switch', { exact: true }).waitFor();
    await page.getByText('fi.example.net', { exact: true }).waitFor();
    assert.equal(await page.getByText('Traffic Statistics', { exact: true }).count(), 0);
    const actualPower = await samplePower(page.locator('.gr-tunnel-power'), page.locator('.gr-tunnel-card > .container'));
    const actualTunnelWidth = await page.locator('.gr-tunnel-card').evaluate((element) => element.getBoundingClientRect().width);
    await page.locator('.gr-tunnel').screenshot({ path: resolve(wizardOutput, 'run-connected.png'), animations: 'disabled' });
    tunnelRun = { state: 'blocked', revision: plan.revision, priority: 2, killSwitch: true, error: 'tunnel-interrupted' };
    await page.getByText('Direct access for protected traffic is blocked.', { exact: true }).waitFor();
    assert.equal(await page.getByText('fi.example.net', { exact: true }).count(), 0);
    tunnelRun = { ...tunnelRun, protectionHeld: true, error: 'xray-endpoint-denied' };
    await page.getByText('Direct access for protected traffic is blocked. The REALITY server must use a public IP address outside the router’s local networks.', { exact: true }).waitFor();
    await disconnect.click();
    await page.getByText('Disconnecting…', { exact: true }).waitFor();
    tunnelRun = { state: 'stopped' };
    await page.getByText('Disconnected', { exact: true }).waitFor();
    tunnelRun = { state: 'error', revision: plan.revision, killSwitch: true, protectionHeld: true, error: 'tunnel-protection-failed' };
    await page.getByRole('alert').getByText('REALITY could not apply or remove the saved Kill Switch rules.').waitFor();
    await disconnect.click();
    await page.getByText('Disconnecting…', { exact: true }).waitFor();
    tunnelRun = { state: 'stopped' };
    await page.getByText('Disconnected', { exact: true }).waitFor();
    await gear.click();
    await killSwitchControl.press('Space');
    await applyOptions.click();
    await options.waitFor({ state: 'hidden' });
    await connect.click();
    await page.getByText('Connecting…', { exact: true }).waitFor();
    assert.equal(tunnelRun.killSwitch, false);
    tunnelRun = { state: 'error', revision: plan.revision, killSwitch: false, error: 'tunnel-interrupted' };
    await page.getByRole('alert').getByText('The router’s normal traffic policy is restored.', { exact: false }).waitFor();
    assert.equal(await page.locator('.gr-kill-switch-tag').count(), 0);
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

    await page.setViewportSize({ width: 1280, height: 850 });
    await page.evaluate(async () => {
        const app = document.querySelector('#app').__vue__;
        const Vue = app.$options._base;
        const source = await (await fetch('/views/gl-sdk4-ui-vpndashboard.common.js')).text();
        const module = { exports: {} };
        new Function('module', source)(module);
        for (const view of ['core', 'internet', 'vpndashboard']) {
            app.$i18n.mergeLocaleMessage('en', await (await fetch(`/i18n/gl-sdk4-ui-${view}.en.json`)).json());
        }
        // The labels and endpoint data are synthetic so the shared UI can be compared at the same text width.
        app.$i18n.mergeLocaleMessage('en', { vpn: { search_config_placeholder: 'Search profiles' } });
        const { TunnelCard, TunnelConfigs, OptionsDialog } = module.exports.components;
        const peers = [
            { peer_id: 1, name: 'Helsinki', end_point: 'fi.example.net:443' },
            { peer_id: 2, name: 'Stockholm', end_point: 'se.example.net:443' },
            ...Array.from({ length: 19 }, (_, index) => ({ peer_id: index + 3, name: `Test profile ${index}` })),
        ];
        const tunnelData = {
            name: 'REALITY Tunnel', tunnel_id: 1, idx: 2, enabled: true,
            from: { type: 'default' }, to: { type: 'domain', manual: true, domain_list_len: 2,
                domain_list: 'video.example.net\n203.0.113.0/24' },
            via: { type: 'wireguard', configs: [{ group_id: 1, id_list: [2, 1] }] },
            usingViaInfo: { hasUsing: true, type: 'wireguard', group_name: 'provider-fixture', config_name: 'Helsinki' },
            status: { statusString: 'connected', domain: ['fi.example.net'], port: 443 },
        };
        const mount = document.createElement('div');
        document.body.append(mount);
        const reference = new Vue({
            parent: app,
            provide: {
                getAllConfigs: () => ({
                    groups: [{ group_id: 1, group_name: 'provider-fixture', type: 'wireguard', peers }],
                    configMaps: new Map(peers.map((peer) => [`wireguard,1,${peer.peer_id}`, { ...peer, type: 'wireguard' }])),
                }),
                getConnectionMethods: () => ({ list: [], vlanInfos: {} }),
                getClientList: () => [],
            },
            render(h) {
                return h('section', { attrs: { id: 'flint-dashboard-reference' } }, [
                    h('GlCollapse', { props: { name: 'servers', value: [], title: 'Servers', chevronPosition: 'right' } }),
                    h(TunnelCard, { props: { tunnelData, hasPriority: true } }),
                    h(TunnelConfigs, { ref: 'drawer' }),
                    h(OptionsDialog, { ref: 'options', props: { title: 'REALITY Tunnel Options', allowOtherTraffic: true } }),
                ]);
            },
        }).$mount(mount);
        window.dashboardReference = reference;
        reference.$refs.drawer.doShow({ data: tunnelData });
    });
    const stockRoot = page.locator('#flint-dashboard-reference');
    const stockDrawer = stockRoot.getByRole('dialog', { name: /REALITY Tunnel/ });
    const stockSearch = stockDrawer.locator('.search-input');
    const stockProfileCard = stockDrawer.locator('.config-item.is-check').first();
    const stockOrderRow = stockDrawer.locator('.selected-config-item').first();
    const stockReference = 'stock VPN Dashboard components from the verified 4.11.3 firmware image';
    await compareVisual('wizard-search', await sample(stockSearch, 'input'), actualSearch, stockReference);
    await compareVisual('wizard-profile', await sample(stockProfileCard), actualProfileCard, stockReference);
    await compareVisual('wizard-order-row', await sample(stockOrderRow, '.config-info .name'), actualOrderRow, stockReference);
    await stockDrawer.locator('.gl-steps-wrapper').getByText('To', { exact: true }).click();
    const stockManualRadio = stockDrawer.locator('.mode-main .gl-radio-wrapper').filter({ hasText: /^Manual$/ });
    const stockURLRadio = stockDrawer.locator('.mode-main .gl-radio-wrapper').filter({ hasText: /^Subscription URL$/ });
    await compareVisual('destination-manual-radio', await samplePixelAligned(stockManualRadio), actualManualRadio, stockReference);
    await stockDrawer.screenshot({ path: resolve(wizardOutput, 'to-stock-manual.png'), animations: 'disabled' });
    await stockURLRadio.click();
    await compareVisual('destination-url-radio', await samplePixelAligned(stockURLRadio), actualURLRadio, stockReference);
    await stockDrawer.screenshot({ path: resolve(wizardOutput, 'to-stock-url.png'), animations: 'disabled' });
    await stockDrawer.getByRole('button', { name: 'close drawer', exact: true }).click();
    await stockDrawer.waitFor({ state: 'hidden' });
    const stockCard = stockRoot.locator('.tunnel-card-wrapper');
    assert(Math.abs(actualTunnelWidth - await stockCard.evaluate((element) => element.getBoundingClientRect().width)) <= 1);
    const stockPower = stockCard.locator('.tunnel-card__power-btn');
    await stockPower.evaluate((element, anchor) => {
        const { x, y } = element.getBoundingClientRect();
        element.style.left = `${anchor.x % 1 - x % 1}px`;
        element.style.top = `${anchor.y % 1 - y % 1}px`;
    }, actualPower.metrics);
    const powerRatio = await compareVisual('tunnel-power', await samplePower(stockPower, stockCard),
        actualPower, stockReference + ', with a common theme backdrop', false);
    assert(powerRatio <= 0.005, 'tunnel power pixel ratio ' + powerRatio);
    const stockCollapse = stockRoot.locator('.gl-collapse-wrapper');
    await stockCollapse.evaluate((element, width) => { element.style.width = `${width}px`; }, actualServersHeader.metrics.width);
    const stockServersHeader = await sample(stockCollapse.locator('.collapse-header'));
    await compareVisual('servers-disclosure', stockServersHeader, actualServersHeader, 'stock GlCollapse from the firmware image', false);
    await page.evaluate(() => { window.dashboardReference.$refs.options.doShow({ killswitch: true }); });
    const stockOptions = stockRoot.locator('.options-setting-dialog [role="dialog"]');
    await stockOptions.screenshot({ path: resolve(optionsOutput, 'options-stock.png'), animations: 'disabled' });
    const stockKillSwitch = stockOptions.locator('.setting-form > li:first-child .gl-switch');
    await compareVisual('kill-switch', await samplePixelAligned(stockKillSwitch), actualKillSwitch, stockReference);
    await stockOptions.getByRole('button', { name: 'Cancel', exact: true }).click();
    await stockOptions.waitFor({ state: 'hidden' });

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
