(function () {
    'use strict';

    const intervals = [1, 3, 6, 12, 24];
    const text = {
        ru: {
            title: 'Подписки', add: 'Добавить подписку', reload: 'Обновить статус',
            empty: 'Добавьте подписку, чтобы загрузить профили REALITY.',
            active: 'Профили', last: 'Последнее обновление', next: 'Следующая попытка',
            enabled: 'Обновление включено', disabled: 'Обновление приостановлено',
            edit: 'Настроить', refresh: 'Обновить сейчас', pause: 'Приостановить', resume: 'Включить',
            rollback: 'Вернуть список', remove: 'Удалить', removePrompt: 'Удалить подписку и сохранённые списки этой подписки?',
            servers: 'Серверы', hideServers: 'Скрыть серверы', previousPage: 'Назад', nextPage: 'Дальше', excludeNode: 'Исключить',
            id: 'Идентификатор', source: 'Ссылка подписки', hint: 'HTTPS-ссылка на список VLESS + REALITY в формате TXT или Base64.',
            savedHint: 'Оставьте поле пустым, чтобы сохранить текущую ссылку.',
            interval: 'Интервал обновления', hours: 'ч', optional: 'Фильтры и порядок', editSubscription: 'Настройка подписки',
            supportedProfiles: 'Поддерживаемые профили',
            countries: 'Страны', countryHint: 'Например, FI, SE, DE', priority: 'Приоритет стран',
            nameFilter: 'Фильтр по названию', nameFilterHint: 'Можно ввести часть названия или регулярное выражение. Пустое поле оставляет все совместимые профили.',
            nameFilterExample: 'Например, Finland|Sweden', exclude: 'Идентификаторы исключённых профилей',
            save: 'Сохранить', cancel: 'Отмена', loading: 'Загрузка…', due: 'При следующей проверке',
            working: 'Обновление…', configured: 'Подписка сохранена.', updated: 'Список обновлён.',
            unchanged: 'Список актуален.', deferred: 'Следующая попытка начнётся по расписанию.',
            'rolled-back': 'Предыдущий список восстановлен.', removed: 'Подписка удалена.',
            'invalid-source': 'Укажите HTTPS-ссылку подписки на публичном домене.', 'invalid-settings': 'Проверьте идентификатор и фильтры.',
            'invalid-feed': 'Формат списка не поддерживается.', 'no-supported-profiles': 'Подходящие профили REALITY не найдены.',
            'feed-too-large': 'Список превышает допустимый размер.', 'fetch-failed': 'Не удалось загрузить список по HTTPS.',
            'unexpected-http-status': 'Источник подписки вернул ошибку.', 'storage-error': 'Хранилище подписок недоступно.',
            'subscription-not-found': 'Подписка не найдена.', 'update-in-progress': 'Подписка уже обновляется.',
            'subscription-exists': 'Подписка с таким идентификатором уже существует.',
            'unsupported-firmware': 'Эта версия плагина рассчитана на прошивку GL.iNet 4.11.3.',
            'unsupported-ui': 'Совместимые элементы панели GL.iNet недоступны на этой прошивке.',
            'no-previous-snapshot': 'Предыдущий список пока отсутствует.',
            'operation-failed': 'Не удалось выполнить операцию. Обновите статус и повторите.',
        },
        en: {
            title: 'Subscriptions', add: 'Add subscription', reload: 'Reload status',
            empty: 'Add a subscription to load REALITY profiles.',
            active: 'Profiles', last: 'Last update', next: 'Next attempt',
            enabled: 'Updates enabled', disabled: 'Updates paused',
            edit: 'Edit', refresh: 'Update now', pause: 'Pause', resume: 'Enable',
            rollback: 'Restore list', remove: 'Remove', removePrompt: 'Remove this subscription and its saved server lists?',
            servers: 'Servers', hideServers: 'Hide servers', previousPage: 'Back', nextPage: 'Next', excludeNode: 'Exclude',
            id: 'Identifier', source: 'Subscription URL', hint: 'Enter an HTTPS URL for a VLESS + REALITY list in TXT or Base64 format.',
            savedHint: 'Leave blank to keep the current link.',
            interval: 'Update interval', hours: 'h', optional: 'Filters and order', editSubscription: 'Subscription settings',
            supportedProfiles: 'Supported profiles',
            countries: 'Countries', countryHint: 'For example, FI, SE, DE', priority: 'Country priority',
            nameFilter: 'Name filter', nameFilterHint: 'Enter part of a name or a regular expression. Leave blank to keep all compatible profiles.',
            nameFilterExample: 'For example, Finland|Sweden', exclude: 'Excluded profile IDs',
            save: 'Save', cancel: 'Cancel', loading: 'Loading…', due: 'At the next check',
            working: 'Updating…', configured: 'Subscription saved.', updated: 'Server list updated.',
            unchanged: 'The list is current.', deferred: 'The next attempt will run on schedule.',
            'rolled-back': 'Previous list restored.', removed: 'Subscription removed.',
            'invalid-source': 'Enter an HTTPS subscription URL on a public domain.', 'invalid-settings': 'Check the identifier and filters.',
            'invalid-feed': 'The list uses an unsupported format.', 'no-supported-profiles': 'No matching REALITY profiles were found.',
            'feed-too-large': 'The server list exceeds the size limit.', 'fetch-failed': 'Could not download the list over HTTPS.',
            'unexpected-http-status': 'The subscription source returned an error.', 'storage-error': 'Subscription storage is unavailable.',
            'subscription-not-found': 'Subscription not found.', 'update-in-progress': 'The subscription is being updated.',
            'subscription-exists': 'A subscription with this identifier already exists.',
            'unsupported-firmware': 'This version of the plugin supports GL.iNet firmware 4.11.3.',
            'unsupported-ui': 'Compatible GL.iNet admin controls are unavailable on this firmware.',
            'no-previous-snapshot': 'There is no previous list yet.',
            'operation-failed': 'The operation failed. Reload the status and try again.',
        },
    };

    function list(value) {
        return Array.isArray(value) ? value : [];
    }

    function split(value) {
        return value.split(',').map((item) => item.trim()).filter(Boolean);
    }

    function formatDate(value, locale) {
        const date = new Date(value);
        return Number.isNaN(date.getTime()) ? '—' : new Intl.DateTimeFormat(locale, {
            dateStyle: 'medium', timeStyle: 'short',
        }).format(date);
    }

    function actionButton(h, label, action, disabled, visualType = 'default', htmlType = 'button') {
        return h('gl-button', {
            key: label,
            attrs: { type: htmlType },
            props: { type: visualType, disabled: Boolean(disabled) },
            on: action ? { click: action } : {},
        }, label);
    }

    const rpcObject = 'glinet-reality';
    const tunnelText = {
        en: {
            tunnel: 'Tunnel', profilesTab: 'Subscriptions', title: 'Tunnel settings', edit: 'Configure tunnel',
            saved: 'Tunnel configuration saved.', empty: 'Choose servers, clients, and destinations.',
            configOnly: 'These settings are stored for REALITY. Saving does not start a tunnel.',
            selected: 'Connection order', noProfiles: 'Refresh a subscription to load servers.',
            filterProfiles: 'Search profiles', filterClients: 'Name or MAC address',
            clients: 'Client source', all: 'All LAN clients', include: 'Select devices', exclude: 'Exclude devices',
            clientLoad: 'The router client list is unavailable. You can enter a MAC address.',
            manualClient: 'MAC address', addDevice: 'Add device', invalidMac: 'Enter a unicast MAC address.',
            targets: 'Destination lists', listName: 'List name', listEnabled: 'Use list', addList: 'Add list',
            stockImport: 'Copy list from VPN Dashboard',
            stockUnavailable: 'A single compatible destination list could not be read from VPN Dashboard.',
            stockList: 'VPN Dashboard destinations',
            domains: 'Domains, IP addresses, or CIDR ranges. One entry per line.',
            remove: 'Remove', cancel: 'Cancel', back: 'Back', next: 'Next', save: 'Save settings', loading: 'Loading…',
            unavailable: 'Unavailable profile', useError: 'Select at least one profile. Remove unavailable profiles.',
            fromError: 'Select at least one device for this mode.',
            toError: 'Name each list, add destinations, and enable at least one list.',
            'invalid-tunnel-settings': 'Check the profiles, client selection, and destination lists.',
            'tunnel-settings-changed': 'Settings changed in another session. Close and reopen the editor to review them.',
            'tunnel-profile-unavailable': 'A selected profile is unavailable. Reopen the editor to update the selection.',
            tooLarge: 'The destination lists exceed the size limit for one configuration.',
            check: 'Check configuration', checking: 'Checking…', checkPassed: 'Xray accepted all selected configurations.',
            checkPartial: 'Xray accepted only some selected configurations.',
            profileNumber: 'Profile', candidateValidated: 'Accepted by Xray',
            domainsCount: 'Domains', networksV4: 'IPv4 addresses and ranges', networksV6: 'IPv6 addresses and ranges',
            'tunnel-not-configured': 'Save the tunnel configuration first.',
            'tunnel-check-in-progress': 'A configuration check is in progress.',
            'no-valid-tunnel-profile': 'None of the selected profiles passed validation.',
            'xray-config-rejected': 'Xray rejected the configuration.',
            'xray-unavailable': 'Xray is unavailable.',
            'probe-timeout': 'The check timed out.',
            start: 'Connect', stop: 'Disconnect',
            stopped: 'Disconnected', connecting: 'Connecting…', connected: 'Connected',
            stopping: 'Disconnecting…', blocked: 'Protected traffic is blocked.',
            'stock-vpn-active': 'Disconnect the active tunnel in VPN Dashboard before starting REALITY.',
            'stock-vpn-unknown': 'The state of the stock VPN could not be verified.',
            'tunnel-runtime-unavailable': 'Tunnel control is unavailable.',
            'tunnel-network-unsupported': 'This network configuration is outside the IPv4 trial scope.',
            trialLimit: 'The trial stops automatically after {seconds} seconds.',
            'tunnel-start-failed': 'No selected profile passed the HTTPS check.',
            'socks-unavailable': 'The local Xray test port is unavailable.',
            'tunnel-watchdog-failed': 'The automatic rollback timer could not be prepared.',
            'tunnel-dns-relay-failed': 'The HTTPS check passed, but DNS over REALITY did not respond.',
            'tunnel-dns-classifier-failed': 'The router’s DNS service for the destination lists did not respond.',
            'tunnel-policy-prepare-failed': 'Could not prepare routing for the selected destinations.',
            'tunnel-policy-apply-failed': 'Could not activate routing for the selected destinations.',
            'tunnel-interrupted': 'The REALITY tunnel stopped responding.',
            'tunnel-cleanup-failed': 'Tunnel shutdown could not be verified.',
            changesPending: 'The current connection uses the previous settings.',
            'update-in-progress': 'A tunnel operation is in progress.',
            runError: 'Could not control the tunnel. Check its current status.',
            'storage-error': 'Tunnel settings could not be read or saved.',
            error: 'Could not load or save tunnel settings.',
        },
        ru: {
            tunnel: 'Туннель', profilesTab: 'Подписки', title: 'Настройки туннеля', edit: 'Настроить туннель',
            saved: 'Настройки туннеля сохранены.', empty: 'Выберите серверы, клиентов и назначения.',
            configOnly: 'Настройки сохраняются для REALITY. Запуск туннеля выполняется отдельно.',
            selected: 'Порядок подключения', noProfiles: 'Обновите подписку, чтобы загрузить серверы.',
            filterProfiles: 'Поиск профилей', filterClients: 'Имя или MAC-адрес',
            clients: 'Источник трафика', all: 'Все клиенты LAN', include: 'Выбрать устройства', exclude: 'Исключить устройства',
            clientLoad: 'Список клиентов роутера недоступен. Можно указать MAC-адрес.',
            manualClient: 'MAC-адрес', addDevice: 'Добавить устройство', invalidMac: 'Введите MAC-адрес устройства.',
            targets: 'Списки назначений', listName: 'Название списка', listEnabled: 'Использовать список', addList: 'Добавить список',
            stockImport: 'Скопировать список из VPN Dashboard',
            stockUnavailable: 'Не удалось прочитать единственный совместимый список назначений из VPN Dashboard.',
            stockList: 'Назначения VPN Dashboard',
            domains: 'Домены, IP-адреса или подсети CIDR. Одна запись на строку.',
            remove: 'Удалить', cancel: 'Отмена', back: 'Назад', next: 'Далее', save: 'Сохранить настройки', loading: 'Загрузка…',
            unavailable: 'Профиль недоступен', useError: 'Выберите хотя бы один профиль. Удалите недоступные профили.',
            fromError: 'Выберите хотя бы одно устройство для этого режима.',
            toError: 'Назовите каждый список, добавьте назначения и включите хотя бы один список.',
            'invalid-tunnel-settings': 'Проверьте профили, выбор клиентов и списки назначений.',
            'tunnel-settings-changed': 'Настройки изменились в другом сеансе. Закройте и снова откройте мастер.',
            'tunnel-profile-unavailable': 'Один из выбранных профилей недоступен. Откройте мастер заново и проверьте выбор.',
            tooLarge: 'Списки назначений превышают допустимый размер одной конфигурации.',
            check: 'Проверить конфигурацию', checking: 'Проверка…', checkPassed: 'Xray принял конфигурации всех выбранных профилей.',
            checkPartial: 'Xray принял конфигурации только части выбранных профилей.',
            profileNumber: 'Профиль', candidateValidated: 'Xray принял конфигурацию',
            domainsCount: 'Домены', networksV4: 'IPv4-адреса и подсети', networksV6: 'IPv6-адреса и подсети',
            'tunnel-not-configured': 'Сначала сохраните настройки туннеля.',
            'tunnel-check-in-progress': 'Проверка конфигурации уже идёт.',
            'no-valid-tunnel-profile': 'Ни один выбранный профиль не прошёл проверку.',
            'xray-config-rejected': 'Xray отклонил конфигурацию.',
            'xray-unavailable': 'Xray недоступен.',
            'probe-timeout': 'Время проверки истекло.',
            start: 'Подключить', stop: 'Отключить',
            stopped: 'Отключён', connecting: 'Подключение…', connected: 'Подключён',
            stopping: 'Отключение…', blocked: 'Защищённый трафик заблокирован.',
            'stock-vpn-active': 'Отключите активный туннель в VPN Dashboard перед запуском REALITY.',
            'stock-vpn-unknown': 'Не удалось определить состояние штатного VPN.',
            'tunnel-runtime-unavailable': 'Управление туннелем недоступно.',
            'tunnel-network-unsupported': 'Настройки сети выходят за пределы пробного режима IPv4.',
            trialLimit: 'Пробный запуск остановится автоматически через {seconds} секунд.',
            'tunnel-start-failed': 'Ни один выбранный профиль не прошёл проверку HTTPS.',
            'socks-unavailable': 'Локальный порт проверки Xray недоступен.',
            'tunnel-watchdog-failed': 'Не удалось подготовить таймер автоматического отката.',
            'tunnel-dns-relay-failed': 'Проверка HTTPS прошла, но DNS через REALITY не ответил.',
            'tunnel-dns-classifier-failed': 'Служба DNS для списков назначений не ответила.',
            'tunnel-policy-prepare-failed': 'Не удалось подготовить маршрутизацию для выбранных назначений.',
            'tunnel-policy-apply-failed': 'Не удалось включить маршрутизацию для выбранных назначений.',
            'tunnel-interrupted': 'Туннель REALITY перестал отвечать.',
            'tunnel-cleanup-failed': 'Не удалось подтвердить остановку туннеля.',
            changesPending: 'Текущее подключение использует предыдущие настройки.',
            'update-in-progress': 'Туннель уже выполняет другую операцию.',
            runError: 'Не удалось управлять туннелем. Проверьте его текущий статус.',
            'storage-error': 'Не удалось прочитать или сохранить настройки туннеля.',
            error: 'Не удалось загрузить или сохранить настройки туннеля.',
        },
    };

    const wizardSteps = ['Use', 'From', 'To'].map((title) => ({ step: title.toLowerCase(), title }));
    const sourceModes = ['all', 'include', 'exclude'];
    const profileKey = ({ subscription, id }) => subscription + ':' + id;
    const nodeAddress = ({ host, port }) => {
        if (!host || !port) return '';
        return (host.includes(':') ? '[' + host.replace(/^\[|\]$/g, '') + ']' : host) + ':' + port;
    };

    const tunnelEditor = {
        props: ['request', 'language'],
        data() {
            return {
                plan: null, draft: null, visible: false, saving: false, step: 'use', notice: '', loadError: '', error: '',
                catalog: [], catalogLoading: false, catalogError: '', devices: [], devicesError: false,
                profileSearch: '', deviceSearch: '', manualMac: '', stockLoading: false,
                deviceSelections: { include: [], exclude: [] }, checkResult: null, checkError: '', checking: false,
                runtime: null, runBusy: false, runError: '', runTimer: null, runEpoch: 0, closed: false,
            };
        },
        computed: {
            words() { return tunnelText[this.language]; },
            catalogByKey() { return new Map(this.catalog.map((node) => [profileKey(node), node])); },
        },
        created() {
            this.loadPlan();
        },
        beforeDestroy() {
            this.closed = true;
            clearTimeout(this.runTimer);
        },
        methods: {
            async loadPlan() {
                this.loadError = '';
                try {
                    const { plan, run } = await this.request('tunnel_plan');
                    this.plan = plan;
                    this.runtime = run ?? null;
                    this.pollRuntime();
                } catch (error) {
                    this.loadError = this.words[error.message] || this.words.error;
                }
            },
            pollRuntime() {
                clearTimeout(this.runTimer);
                if (!this.runtime || this.closed || this.runBusy) return;
                const epoch = this.runEpoch;
                this.runTimer = setTimeout(async () => {
                    if (this.closed || epoch !== this.runEpoch) return;
                    try {
                        const { run } = await this.request('tunnel_status');
                        if (!this.closed && epoch === this.runEpoch) this.runtime = run ?? null;
                    } catch (error) {
                        if (!this.closed && epoch === this.runEpoch) this.runError = this.words[error.message] || this.words.runError;
                    } finally {
                        if (epoch === this.runEpoch) this.pollRuntime();
                    }
                }, ['connecting', 'stopping'].includes(this.runtime.state) ? 750 : 3000);
            },
            async controlRuntime() {
                if (this.runBusy || !this.runtime) return;
                const stopping = ['connecting', 'connected', 'blocked'].includes(this.runtime.state);
                if (!stopping && !this.plan?.revision) return;
                this.runEpoch++;
                this.runBusy = true;
                this.runError = '';
                try {
                    const reply = stopping
                        ? await this.request('stop_tunnel')
                        : await this.request('start_tunnel', { revision: this.plan.revision });
                    this.runtime = reply.run ?? null;
                } catch (error) {
                    this.runError = this.words[error.message] || this.words.runError;
                } finally {
                    this.runBusy = false;
                    this.pollRuntime();
                }
            },
            async checkConfiguration() {
                if (this.checking || !this.plan?.revision) return;
                this.checking = true;
                this.checkResult = null;
                this.checkError = '';
                try {
                    this.checkResult = (await this.request('check_tunnel')).update;
                } catch (error) {
                    this.checkError = this.words[error.message] || this.words.error;
                } finally {
                    this.checking = false;
                }
            },
            async loadCatalog(draft) {
                this.catalogLoading = true;
                try {
                    const catalog = [];
                    const { entries } = await this.request('list');
                    for (const entry of list(entries).filter((entry) => entry.activeProfiles > 0)) {
                        let offset = 0;
                        for (;;) {
                            const { profiles } = await this.request('profiles', { id: entry.id, offset });
                            catalog.push(...profiles.nodes.map((node) => ({ ...node, subscription: entry.id })));
                            const next = profiles.offset + profiles.nodes.length;
                            if (next >= profiles.total || next <= offset || this.draft !== draft) break;
                            offset = next;
                        }
                        if (this.draft !== draft) return;
                    }
                    if (this.draft === draft) this.catalog = catalog;
                } catch (error) {
                    if (this.draft === draft) this.catalogError = this.words[error.message] || this.words.error;
                } finally {
                    if (this.draft === draft) this.catalogLoading = false;
                }
            },
            async loadClients(draft) {
                try {
                    const result = await this.$rpcRequest('call', ['sid', 'clients', 'get_list', {}], { isCancel: false });
                    if (!Array.isArray(result?.clients)) throw new Error('client-list');
                    if (this.draft !== draft) return;
                    const devices = result.clients.flatMap((client) => {
                        if (typeof client?.mac !== 'string' || !this.validMac(client.mac)) return [];
                        const mac = client.mac.toLowerCase();
                        const label = [client.alias, client.name].find((item) => typeof item === 'string' && item.trim());
                        return [{ mac, label: label || mac }];
                    });
                    this.devices = [...new Map(devices.map((device) => [device.mac, device])).values()];
                } catch {
                    if (this.draft === draft) this.devicesError = true;
                }
            },
            async openEditor(step) {
                if (this.visible || this.saving) return;
                await this.loadPlan();
                if (!this.plan || this.loadError || this.visible) return;
                const draft = structuredClone(this.plan);
                draft.profiles = list(draft.profiles);
                draft.source.devices = list(draft.source.devices);
                draft.lists = list(draft.lists);
                this.deviceSelections = { include: [], exclude: [] };
                if (draft.source.mode !== 'all') this.deviceSelections[draft.source.mode] = draft.source.devices;
                this.catalog = [];
                this.devices = [];
                this.profileSearch = '';
                this.deviceSearch = '';
                this.manualMac = '';
                this.devicesError = false;
                this.catalogError = '';
                this.notice = '';
                this.error = '';
                this.step = step;
                this.draft = draft;
                this.visible = true;
                this.loadCatalog(draft);
                this.loadClients(draft);
            },
            close() { this.visible = false; },
            goTo(step) { this.error = ''; this.step = step; },
            validMac(value) {
                return /^(?:[0-9a-f]{2}:){5}[0-9a-f]{2}$/i.test(value) &&
                    (parseInt(value.slice(0, 2), 16) & 1) === 0 && value !== '00:00:00:00:00:00';
            },
            addDevice(event) {
                event.preventDefault();
                const mac = this.manualMac.trim().toLowerCase();
                if (!this.validMac(mac)) {
                    this.error = this.words.invalidMac;
                    return;
                }
                this.selectDevices([...new Set([...this.draft.source.devices, mac])]);
                this.manualMac = '';
            },
            selectProfiles(keys) {
                const existing = new Map(this.draft.profiles.map((profile) => [profileKey(profile), profile]));
                this.draft.profiles = keys.flatMap((key) => {
                    if (existing.has(key)) return [existing.get(key)];
                    const profile = this.catalogByKey.get(key);
                    return profile ? [{ subscription: profile.subscription, id: profile.id }] : [];
                });
                this.error = '';
            },
            changeSource(mode) {
                this.draft.source = { mode, devices: list(this.deviceSelections[mode]) };
                this.error = '';
            },
            selectDevices(devices) {
                this.deviceSelections[this.draft.source.mode] = devices;
                this.draft.source.devices = devices;
                this.error = '';
            },
            async importStockList() {
                if (!this.draft || this.stockLoading || this.draft.lists.length >= 16) return;
                const draft = this.draft;
                this.stockLoading = true;
                this.error = '';
                try {
                    const result = await this.$rpcRequest('call', ['sid', 'vpn-client', 'get_tunnel', {}], { isCancel: false });
                    if (this.draft !== draft || !this.visible) return;
                    const matches = list(result?.tunnels).map((tunnel) => tunnel?.to)
                        .filter((to) => to?.type === 'domain' && typeof to.domain_list === 'string' && to.domain_list.trim());
                    if (matches.length !== 1 || new TextEncoder().encode(matches[0].domain_list).length > 8192) {
                        this.error = this.words.stockUnavailable;
                        return;
                    }
                    const name = this.words.stockList;
                    let label = name;
                    for (let suffix = 2; draft.lists.some((group) => group.name.trim().toLowerCase() === label.toLowerCase()); suffix++) {
                        label = name + ' ' + suffix;
                    }
                    if (draft.lists.length < 16) {
                        draft.lists.push({ name: label, enabled: true, destinations: matches[0].domain_list });
                    }
                } catch {
                    if (this.draft === draft && this.visible) this.error = this.words.stockUnavailable;
                } finally {
                    this.stockLoading = false;
                }
            },
            validateStep(step) {
                if (step === 'use' && (!this.draft.profiles.length || this.draft.profiles.some((profile) => !this.catalogByKey.has(profileKey(profile))))) {
                    return this.words.useError;
                }
                if (step === 'from' && this.draft.source.mode !== 'all' && !this.draft.source.devices.length) {
                    return this.words.fromError;
                }
                if (step === 'to' && (!this.draft.lists.some((group) => group.enabled) ||
                    this.draft.lists.some((group) => !group.name.trim() || !group.destinations.trim()))) {
                    return this.words.toError;
                }
                return '';
            },
            next() {
                const error = this.validateStep(this.step);
                if (error) { this.error = error; return; }
                this.goTo(wizardSteps[wizardSteps.findIndex(({ step }) => step === this.step) + 1].step);
            },
            async save() {
                if (this.saving || this.catalogLoading || this.catalogError) return;
                for (const { step } of wizardSteps) {
                    const error = this.validateStep(step);
                    if (error) { this.step = step; this.error = error; return; }
                }
                const { mode, devices } = this.draft.source;
                const plan = { ...this.draft, source: mode === 'all' ? { mode } : { mode, devices } };
                if (new TextEncoder().encode(JSON.stringify({ plan, action: 'save_tunnel_plan' })).length > 16384) {
                    this.step = 'to';
                    this.error = this.words.tooLarge;
                    return;
                }
                this.saving = true;
                this.error = '';
                try {
                    this.plan = (await this.request('save_tunnel_plan', { plan })).plan;
                    this.notice = this.words.saved;
                    this.checkResult = null;
                    this.checkError = '';
                    this.close();
                } catch (error) {
                    this.error = this.words[error.message] || this.words.error;
                } finally {
                    this.saving = false;
                }
            },
            renderUse(h) {
                const words = this.words;
                const profiles = this.draft.profiles;
                const query = this.profileSearch.trim().toLowerCase();
                const found = this.catalog.filter((profile) => [profile.name, profile.host, profile.subscription]
                    .some((value) => String(value || '').toLowerCase().includes(query)));
                const rows = found.map((profile) => h('GlCheckbox', { key: profileKey(profile), props: { value: profileKey(profile) } }, [
                    h('span', { class: 'gr-wizard-option' }, [
                        h('span', profile.name),
                        h('small', [profile.subscription, nodeAddress(profile)].filter(Boolean).join(' · ')),
                    ]),
                ]));
                return h('div', { class: 'gr-wizard-columns' }, [
                    h('div', [
                        h('gl-search-input', {
                            attrs: { placeholder: words.filterProfiles },
                            on: { input: (value) => { this.profileSearch = value; } },
                            props: { value: this.profileSearch },
                        }),
                        this.catalogLoading ? h('p', words.loading) : null,
                        this.catalogError ? h('p', { attrs: { role: 'alert' } }, this.catalogError) : null,
                        !this.catalogLoading && !this.catalogError && !this.catalog.length ? h('p', words.noProfiles) : null,
                        h('GlCheckboxGroup', {
                            attrs: { min: '1fr' },
                            props: { value: profiles.map(profileKey), max: 32 },
                            on: { input: this.selectProfiles },
                        }, rows),
                    ]),
                    h('div', [
                        h('h3', words.selected),
                        h('GlDraggableSort', {
                            class: 'gr-wizard-order', props: { list: profiles, tag: 'ol' },
                            on: { change: (order) => { this.draft.profiles = order; } },
                        }, profiles.map((profile) => h('li', { class: 'sort-handle', key: profileKey(profile) }, [
                            h('span', { class: 'iconfont icon-collapse', attrs: { 'aria-hidden': 'true' } }),
                            h('span', this.catalogByKey.get(profileKey(profile))?.name || (this.catalogLoading ? words.loading : words.unavailable)),
                            actionButton(h, words.remove, () => this.selectProfiles(profiles.map(profileKey).filter((key) => key !== profileKey(profile)))),
                        ]))),
                    ]),
                ]);
            },
            renderFrom(h) {
                const words = this.words;
                const { source } = this.draft;
                const query = this.deviceSearch.trim().toLowerCase();
                const known = new Map(this.devices.map((device) => [device.mac, device]));
                for (const mac of source.devices) if (!known.has(mac)) known.set(mac, { mac, label: mac });
                return h('div', [
                    h('h3', words.clients),
                    h('GlToggle', { class: 'gr-wizard-source-toggle', props: { value: source.mode }, on: { input: this.changeSource } }, sourceModes.map((mode) =>
                        h('GlToggleItem', { key: mode, props: { value: mode, label: words[mode] } }))),
                    source.mode === 'all' ? null : h('div', { class: 'gr-wizard-fields' }, [
                        this.devicesError ? h('p', words.clientLoad) : null,
                        h('gl-search-input', {
                            props: { value: this.deviceSearch }, attrs: { placeholder: words.filterClients },
                            on: { input: (value) => { this.deviceSearch = value; } },
                        }),
                        h('GlCheckboxGroup', {
                            attrs: { min: 'min(100%, 210px)' }, props: { value: source.devices, max: 128 },
                            on: { input: this.selectDevices },
                        }, [...known.values()].filter(({ mac, label }) => mac.includes(query) || label.toLowerCase().includes(query)).map(({ mac, label }) =>
                            h('GlCheckbox', { key: mac, props: { value: mac } }, [
                                h('span', { class: 'gr-wizard-option' }, [h('span', label), label === mac ? null : h('small', mac)]),
                            ]))),
                        h('form', { class: 'gr-actions', on: { submit: this.addDevice } }, [
                            h('input', {
                                class: 'gr-mac-input',
                                attrs: { 'aria-label': words.manualClient, placeholder: '02:00:00:00:00:01' },
                                domProps: { value: this.manualMac }, on: { input: (event) => { this.manualMac = event.target.value; } },
                            }),
                            actionButton(h, words.addDevice, null, !this.manualMac, 'default', 'submit'),
                        ]),
                    ]),
                ]);
            },
            renderTo(h) {
                const words = this.words;
                const lists = this.draft.lists;
                return h('div', { class: 'gr-wizard-fields' }, [
                    h('h3', words.targets),
                    ...lists.map((group, index) => h('fieldset', { key: index, class: 'gr-destination-list' }, [
                        h('label', { class: 'gr-field' }, [h('span', words.listName), h('input', {
                            attrs: { maxlength: 64 }, domProps: { value: group.name },
                            on: { input: (event) => { group.name = event.target.value; } },
                        })]),
                        h('GlCheckboxGroup', {
                            props: { value: group.enabled ? ['enabled'] : [] },
                            on: { input: (value) => { group.enabled = value.includes('enabled'); } },
                        }, [h('GlCheckbox', { props: { value: 'enabled' } }, words.listEnabled)]),
                        h('label', { class: 'gr-field' }, [h('span', words.domains), h('textarea', {
                            attrs: { rows: 5, maxlength: 8192 }, domProps: { value: group.destinations },
                            on: { input: (event) => { group.destinations = event.target.value; } },
                        })]),
                        actionButton(h, words.remove, () => lists.splice(index, 1)),
                    ])),
                    h('div', { class: 'gr-actions' }, [
                        actionButton(h, words.addList, () => lists.push({ name: '', enabled: true, destinations: '' }), lists.length >= 16),
                        actionButton(h, words.stockImport, this.importStockList, lists.length >= 16 || this.stockLoading || this.saving),
                    ]),
                ]);
            },
            renderWizard(h) {
                const words = this.words;
                const index = wizardSteps.findIndex(({ step }) => step === this.step);
                const body = [this.renderUse, this.renderFrom, this.renderTo][index];
                return h('gl-drawer', {
                    attrs: {
                        title: words.title, visible: this.visible, 'wrapper-closable': false, 'show-close': true,
                        'before-close': (done) => { if (!this.saving) done(); },
                    },
                    on: {
                        'update:visible': (visible) => { if (!visible) this.close(); },
                        closed: () => { if (!this.visible) this.draft = null; },
                    },
                }, [h('div', { class: 'gr-form' }, [
                    h('div', { class: 'gr-drawer-body' }, [
                        h('gl-steps', {
                            props: { steps: wizardSteps, step: this.step, stepKey: 'step', allowClickStep: !this.saving },
                            on: { change: this.goTo },
                            scopedSlots: { title: ({ data }) => h('span', data.title) },
                        }),
                        this.error ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.error) : null,
                        body(h),
                    ]),
                    h('footer', { class: 'gr-drawer-footer', key: this.step }, [
                        actionButton(h, words.cancel, this.close, this.saving),
                        index > 0 ? actionButton(h, words.back, () => this.goTo(wizardSteps[index - 1].step), this.saving) : null,
                        index < wizardSteps.length - 1
                            ? actionButton(h, words.next, this.next, this.saving || index === 0 && (this.catalogLoading || this.catalogError), 'primary')
                            : actionButton(h, words.save, this.save, this.saving || this.catalogLoading || this.catalogError, 'primary'),
                    ]),
                ])]);
            },
            renderCheck(h) {
                const words = this.words;
                const result = this.checkResult;
                const report = result?.tunnel;
                if (this.checkError) return h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.checkError);
                if (!report || report.revision !== this.plan?.revision) return null;
                const message = result.error
                    ? words[result.error] || words.error
                    : result.state === 'tunnel-config-partial' ? words.checkPartial : words.checkPassed;
                return h('div', { class: 'gr-check-result', attrs: { role: result.error ? 'alert' : 'status' } }, [
                    h('p', message),
                    h('ul', report.attempts.map((attempt) => h('li', { key: attempt.priority }, [
                        words.profileNumber + ' ' + attempt.priority + ' · ',
                        attempt.error ? words[attempt.error] || words.error : words.candidateValidated,
                    ]))),
                    h('p', [
                        words.domainsCount + ' ' + report.domains,
                        words.networksV4 + ' ' + report.ipv4,
                        words.networksV6 + ' ' + report.ipv6,
                    ].join(' · ')),
                ]);
            },
        },
        render(h) {
            const words = this.words;
            const card = this.plan;
            const selectedCount = list(card?.profiles).length;
            const listCount = list(card?.lists).filter((group) => group.enabled).length;
            const source = card?.source?.mode || 'all';
            const block = !card && !this.loadError;
            const runtime = this.runtime;
            const canStop = ['connecting', 'connected', 'blocked'].includes(runtime?.state);
            return h('section', { class: 'gr-tunnel', attrs: { 'aria-label': words.tunnel } }, [
                h('gl-card', [
                    h('h2', words.tunnel),
                    runtime ? h('p', { attrs: { role: 'status' } }, [
                        runtime.state === 'error' ? words[runtime.error] || words.runError : words[runtime.state],
                        runtime.state === 'connected' && runtime.priority ? ' · ' + words.profileNumber + ' ' + runtime.priority : '',
                    ]) : h('p', words.configOnly),
                    this.runError ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.runError) : null,
                    runtime?.trialSeconds ? h('p', words.trialLimit.replace('{seconds}', String(runtime.trialSeconds))) : null,
                    canStop && runtime?.revision !== card?.revision ? h('p', words.changesPending) : null,
                    this.loadError ? h('p', { attrs: { role: 'alert' } }, this.loadError) : null,
                    this.notice ? h('p', { attrs: { role: 'status' } }, this.notice) : null,
                    block ? h('p', words.loading) : null,
                    card && !selectedCount ? h('p', words.empty) : null,
                    card && selectedCount ? h('div', { class: 'gr-actions' }, [
                        actionButton(h, 'Use · ' + selectedCount, () => this.openEditor('use')),
                        actionButton(h, 'From · ' + words[source], () => this.openEditor('from')),
                        actionButton(h, 'To · ' + listCount, () => this.openEditor('to')),
                    ]) : null,
                    h('div', { class: 'gr-actions' }, [
                        runtime ? actionButton(h, canStop ? words.stop : words.start, this.controlRuntime,
                            this.runBusy || runtime.state === 'stopping' || runtime.error === 'tunnel-cleanup-failed' ||
                                !canStop && !card?.revision, 'primary') : null,
                        actionButton(h, words.edit, () => this.openEditor('use'), block, runtime ? undefined : 'primary'),
                        selectedCount ? actionButton(h, this.checking ? words.checking : words.check, this.checkConfiguration, this.checking) : null,
                    ]),
                    this.renderCheck(h),
                ]),
                this.draft ? this.renderWizard(h) : null,
            ]);
        },
    };

    return {
        name: 'glinet-reality',
        data() {
            return { entries: [], loading: true, busy: '', message: '', failed: false, form: null, drawerVisible: false, serverList: null, loadingServers: false, page: 'tunnel' };
        },
        computed: {
            language() {
                const locale = (this.$i18n && this.$i18n.locale) || navigator.language || 'en';
                return locale.slice(0, 2).toLowerCase() === 'ru' ? 'ru' : 'en';
            },
            words() {
                return text[this.language];
            },
            nativeControlsAvailable() {
                const components = this.$options.components;
                return ['gl-button', 'gl-drawer', 'gl-card', 'gl-steps', 'gl-search-input',
                    'GlToggle', 'GlToggleItem', 'GlCheckbox', 'GlCheckboxGroup', 'GlDraggableSort']
                    .every((name) => Boolean(components?.[name]));
            },
        },
        created() {
            if (this.nativeControlsAvailable) this.load();
        },
        mounted() {
            const link = document.createElement('link');
            link.rel = 'stylesheet';
            link.href = '/views/glinet-reality.css';
            document.head.appendChild(link);
            this.$once('hook:beforeDestroy', () => link.remove());
        },
        methods: {
            async request(method, params = {}) {
                const reply = await this.$rpcRequest('call', ['sid', rpcObject, method, params], {
                    timeout: 18000, isCancel: false,
                });
                if (!reply || typeof reply !== 'object') throw new Error('operation-failed');
                if (reply.error) throw new Error(reply.error);
                return reply;
            },
            report(key, failed) {
                this.failed = failed;
                this.message = Object.prototype.hasOwnProperty.call(this.words, key) ? this.words[key] : this.words['operation-failed'];
            },
            async load() {
                this.loading = true;
                try {
                    const reply = await this.request('list');
                    this.entries = list(reply.entries);
                } catch (error) {
                    this.report(error.message, true);
                } finally {
                    this.loading = false;
                }
            },
            edit(entry) {
                this.message = '';
                this.form = {
                    editing: Boolean(entry), id: entry ? entry.id : '', source: '',
                    intervalHours: entry ? entry.intervalHours : 6,
                    countries: entry ? list(entry.countries).join(', ') : '',
                    priority: entry ? list(entry.priority).join(', ') : 'FI, SE',
                    nameFilter: entry ? entry.nameFilter : '', exclude: entry ? list(entry.exclude).join(', ') : '',
                };
                this.drawerVisible = true;
            },
            closeForm() {
                if (this.form) this.form.source = '';
                this.drawerVisible = false;
            },
            async act(method, params, after) {
                if (this.busy) return;
                this.busy = params.id;
                this.message = '';
                try {
                    const reply = await this.request(method, params);
                    if (reply.update && reply.update.state) this.report(reply.update.state, false);
                    if (after) after();
                } catch (error) {
                    this.report(error.message, true);
                } finally {
                    await this.load();
                    if (this.serverList && this.serverList.id === params.id) this.serverList = null;
                    this.busy = '';
                }
            },
            save(event) {
                event.preventDefault();
                const form = this.form;
                if (!form) return;
                const source = form.source.trim();
                form.source = '';
                this.act('configure', {
                    id: form.id, new: !form.editing, source, intervalHours: form.intervalHours,
                    countries: split(form.countries.toUpperCase()), priority: split(form.priority.toUpperCase()),
                    nameFilter: form.nameFilter, exclude: split(form.exclude.toLowerCase()),
                }, this.closeForm);
            },
            remove(entry) {
                if (window.confirm(this.words.removePrompt)) {
                    this.act('remove', { id: entry.id }, () => {
                        if (this.form && this.form.id === entry.id) this.closeForm();
                    });
                }
            },
            async showServers(id, offset) {
                this.loadingServers = true;
                try {
                    const reply = await this.request('profiles', { id, offset });
                    this.serverList = { id, ...reply.profiles };
                } catch (error) {
                    this.report(error.message, true);
                } finally {
                    this.loadingServers = false;
                }
            },
            exclude(entry, node) {
                if (!this.drawerVisible || this.form?.id !== entry.id) this.edit(entry);
                const exclusions = new Set(split(this.form.exclude));
                exclusions.add(node.id);
                this.form.exclude = [...exclusions].join(', ');
            },
            renderDrawer(h) {
                const form = this.form;
                const words = this.words;
                const field = (key, attrs = {}, hint = '') => h('label', { class: 'gr-field' }, [
                    h('span', words[key]),
                    h('input', {
                        ref: key === 'source' ? 'subscriptionSource' : undefined,
                        attrs: { id: 'gr-' + key, ...attrs }, domProps: { value: form[key] },
                        on: { input: (event) => { form[key] = event.target.value; } },
                    }),
                    hint ? h('small', hint) : null,
                ]);
                return h('gl-drawer', {
                    attrs: {
                        title: form.editing ? words.editSubscription : words.add,
                        visible: this.drawerVisible,
                        'wrapper-closable': false,
                        'show-close': true,
                        'before-close': (done) => { if (!this.busy) done(); },
                    },
                    on: {
                        'update:visible': (visible) => { if (!visible) this.closeForm(); },
                        opened: () => { this.$refs.subscriptionSource?.focus(); },
                        closed: () => { if (!this.drawerVisible) this.form = null; },
                    },
                }, [h('form', {
                    class: 'gr-form', attrs: { autocomplete: 'off' }, on: { submit: this.save },
                }, [
                    h('div', { class: 'gr-drawer-body' }, [
                        this.message ? h('p', { class: this.failed ? 'gr-error' : '', attrs: { role: this.failed ? 'alert' : 'status' } }, this.message) : null,
                        field('source', { type: 'password', required: !form.editing, maxlength: 4096, placeholder: 'https://…', autocomplete: 'new-password', autofocus: true },
                            form.editing ? words.savedHint : words.hint),
                        field('id', { required: true, readonly: form.editing, maxlength: 48, pattern: '[a-z0-9][a-z0-9_\\-]{0,47}', placeholder: 'my-provider' }),
                        h('label', { class: 'gr-field' }, [
                            h('span', words.interval),
                            h('select', {
                                attrs: { id: 'gr-interval' }, domProps: { value: form.intervalHours },
                                on: { change: (event) => { form.intervalHours = Number(event.target.value); } },
                            }, intervals.map((value) => h('option', { domProps: { value } }, value + ' ' + words.hours))),
                        ]),
                        h('dl', { class: 'gr-form-policy' }, [
                            h('dt', words.supportedProfiles), h('dd', 'VLESS + REALITY · TCP'),
                        ]),
                        field('nameFilter', { maxlength: 256, placeholder: words.nameFilterExample }, words.nameFilterHint),
                        h('details', [
                            h('summary', words.optional),
                            h('div', { class: 'gr-form-grid' }, [
                                field('countries', { maxlength: 192, placeholder: words.countryHint }),
                                field('priority', { maxlength: 192 }),
                                field('exclude', { maxlength: 8192 }),
                            ]),
                        ]),
                    ]),
                    h('footer', { class: 'gr-drawer-footer' }, [
                        actionButton(h, words.cancel, this.closeForm, this.busy),
                        actionButton(h, words.save, null, this.busy, 'primary', 'submit'),
                    ]),
                ])]);
            },
            renderEntry(h, entry) {
                const words = this.words;
                const available = entry.state !== 'unavailable';
                const disabled = Boolean(this.busy) || !available;
                const servers = this.serverList && this.serverList.id === entry.id ? this.serverList : null;
                const button = (label, action, unavailable = disabled) => actionButton(h, label, action, unavailable);
                const item = (name, value) => h('div', [h('dt', name), h('dd', String(value))]);
                return h('article', { key: entry.id, class: 'gr-entry' }, [
                    h('div', { class: 'gr-entry-title' }, [
                        h('h2', entry.id),
                        h('span', { class: { 'gr-tag': true, 'gr-enabled': available && entry.enabled } },
                            this.busy === entry.id ? words.working : (available ? words[entry.enabled ? 'enabled' : 'disabled'] : '—')),
                    ]),
                    h('dl', { class: 'gr-metrics' }, [
                        item(words.active, available ? entry.activeProfiles : '—'),
                        item(words.last, entry.lastSuccess ? formatDate(entry.lastSuccess, this.language) : '—'),
                        item(words.next, available && entry.enabled ? (entry.nextAttempt ? formatDate(entry.nextAttempt, this.language) : words.due) : '—'),
                    ]),
                    entry.error ? h('p', { class: 'gr-error' }, words[entry.error] || words['operation-failed']) : null,
                    h('div', { class: 'gr-actions' }, [
                        button(servers ? words.hideServers : words.servers, () => {
                            if (servers) this.serverList = null;
                            else this.showServers(entry.id, 0);
                        }, disabled || this.loadingServers || !entry.activeProfiles),
                        button(words.refresh, () => this.act('refresh', { id: entry.id }), disabled || !entry.enabled),
                        button(words.edit, () => this.edit(entry)),
                        button(entry.enabled ? words.pause : words.resume, () => this.act('set_enabled', { id: entry.id, enabled: !entry.enabled })),
                        button(words.rollback, () => this.act('rollback', { id: entry.id }), disabled || !entry.previousProfiles),
                        button(words.remove, () => this.remove(entry)),
                    ]),
                    servers ? this.renderServers(h, entry, servers) : null,
                ]);
            },
            renderServers(h, entry, servers) {
                const words = this.words;
                const button = (label, action, disabled) => actionButton(h, label, action, disabled);
                return h('div', { class: 'gr-servers' }, [
                    h('ul', list(servers.nodes).map((node) => h('li', { key: node.id }, [
                        h('span', node.name || node.id.slice(0, 12)),
                        h('span', { class: 'gr-country' }, node.country || '—'),
                        button(words.excludeNode, () => this.exclude(entry, node), Boolean(this.busy)),
                    ]))),
                    servers.total > servers.limit ? h('div', { class: 'gr-actions' }, [
                        button(words.previousPage, () => this.showServers(entry.id, servers.offset - servers.limit), this.loadingServers || servers.offset === 0),
                        h('span', (servers.offset + 1) + '–' + Math.min(servers.offset + servers.limit, servers.total) + ' / ' + servers.total),
                        button(words.nextPage, () => this.showServers(entry.id, servers.offset + servers.limit), this.loadingServers || servers.offset + servers.limit >= servers.total),
                    ]) : null,
                ]);
            },
        },
        render(h) {
            const words = this.words;
            if (!this.nativeControlsAvailable) {
                return h('p', { class: 'glinet-reality', attrs: { role: 'alert' } }, words['unsupported-ui']);
            }
            const tabs = tunnelText[this.language];
            const profiles = this.page === 'profiles';
            return h('div', { class: 'glinet-reality' }, [
                h('div', { class: 'gr-page-switch' }, [
                    h('GlToggle', {
                        props: { value: this.page, disabled: this.drawerVisible },
                        on: { input: (page) => { this.page = page; } },
                    }, [
                        h('GlToggleItem', { props: { value: 'tunnel', label: tabs.tunnel } }),
                        h('GlToggleItem', { props: { value: 'profiles', label: tabs.profilesTab } }),
                    ]),
                ]),
                !profiles ? h(tunnelEditor, { props: { request: this.request, language: this.language } }) : null,
                profiles ? h('div', [
                    h('header', { class: 'gr-heading' }, [
                        h('div', [h('p', 'REALITY PROXY'), h('h1', words.title)]),
                        h('div', { class: 'gr-actions' }, [
                            actionButton(h, words.reload, this.load, this.loading || this.busy),
                            actionButton(h, words.add, () => this.edit(), this.busy, 'primary'),
                        ]),
                    ]),
                    this.message && !this.form ? h('p', { class: this.failed ? 'gr-notice gr-error' : 'gr-notice', attrs: { role: this.failed ? 'alert' : 'status' } }, this.message) : null,
                    this.form ? this.renderDrawer(h) : null,
                    this.entries.length
                        ? h('div', { class: 'gr-entries' }, this.entries.map((entry) => this.renderEntry(h, entry)))
                        : h('p', { class: 'gr-empty' }, this.loading ? words.loading : words.empty),
                ]) : null,
            ]);
        },
    };
}())
