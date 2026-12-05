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
            servers: 'Серверы', noServers: 'Список серверов пуст.', retry: 'Повторить', previousPage: 'Назад', nextPage: 'Дальше', excludeNode: 'Исключить',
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
            servers: 'Servers', noServers: 'No servers in this subscription.', retry: 'Retry', previousPage: 'Back', nextPage: 'Next', excludeNode: 'Exclude',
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

    function iconButton(h, icon, label, action, options = {}) {
        return h('button', {
            class: ['btn-icon gr-icon-button', options.class],
            attrs: { type: 'button', title: label, 'aria-label': label },
            on: { ...(action ? { click: action } : {}), ...options.on },
        }, [h('span', { class: 'iconfont ' + icon, attrs: { 'aria-hidden': 'true' } })]);
    }

    const rpcObject = 'glinet-reality';
    const viewStylesheet = '/views/glinet-reality.css';
    const tunnelText = {
        en: {
            tunnel: 'Tunnel', profilesTab: 'Subscriptions', title: 'REALITY Tunnel', edit: 'Configure tunnel',
            options: 'Options', optionsTitle: 'REALITY Tunnel Options', apply: 'Apply', killSwitch: 'Kill Switch',
            killSwitchOn: 'Block traffic selected by From and To if REALITY fails.',
            killSwitchOff: 'If REALITY fails, resume the router’s normal traffic policy. Traffic may go out without REALITY.',
            optionsNext: 'The change takes effect on the next connection.',
            optionsError: 'Could not read or save tunnel options.',
            saved: 'Tunnel configuration saved.', empty: 'Choose servers, clients, and destinations.',
            configOnly: 'These settings are stored for REALITY. Saving does not start a tunnel.',
            use: 'Use', from: 'From', to: 'To', profiles: 'Profiles', selected: 'Selected Profile',
            noSelected: 'No profiles selected.', noProfiles: 'Refresh a subscription to load servers.',
            orderHint: 'Drag or use the arrow keys to change connection order.', removeProfile: 'Remove {name}',
            priority: 'Profile priority {number}',
            serverAddress: 'Server Address', serverPort: 'Server Port',
            filterProfiles: 'Search profiles', filterClients: 'Name or MAC address',
            clients: 'Client source', all: 'All LAN clients', include: 'Select devices', exclude: 'Exclude devices',
            clientLoad: 'The router client list is unavailable. You can enter a MAC address.',
            clientMACScope: 'Routing uses the device’s reported MAC address. A client can change it.',
            manualClient: 'MAC address', addDevice: 'Add device', invalidMac: 'Enter a unicast MAC address.',
            targets: 'Select Target Destination', targetDescription: 'Only traffic for the listed domains and IP addresses goes through REALITY.',
            allTargets: 'All Targets', specifiedTargets: 'Specified Domain / IP List',
            allTargetsHint: 'Selected clients use REALITY for IPv4 TCP and UDP traffic. Router and LAN access stay local.',
            targetMode: 'Mode', targetManual: 'Manual', targetURL: 'Subscription URL', targetPrimary: 'Primary Tunnel',
            targetAddresses: { one: '{count} Address', other: '{count} Addresses' },
            targetTotal: 'Total {count}', targetURLHint: 'Use an HTTPS link to a text list, with one destination per line.',
            targetURLSaved: 'Leave blank to keep the saved subscription URL.', targetCheckURL: 'Detect',
            targetURLValid: 'Valid destinations: {count}', targetManualName: 'Manual destinations',
            targetURLAdded: 'Entries added ({count})', targetURLRemoved: 'Entries removed ({count})',
            targetURLApply: 'Apply All Changes saves this list for the next connection.',
            'destination-list-review-required': 'Check the destination list again before applying the update.',
            targetPrimaryHint: 'Uses the destination list of the highest-priority tunnel in VPN Dashboard at each connection.',
            'primary-destinations-unavailable': 'The Primary Tunnel needs a readable domain and IP list in VPN Dashboard.',
            'invalid-destination-list': 'Use a nonempty list of domains, IP addresses, or CIDR ranges. The maximum size is 8 KiB.',
            'invalid-source': 'Enter an HTTPS subscription URL on a public domain.',
            'fetch-failed': 'Could not download the destination list over HTTPS.',
            'feed-too-large': 'The destination list exceeds the size limit.',
            'unexpected-http-status': 'The destination list server returned an error.',
            'invalid-feed': 'Could not read the destination list.',
            domains: 'Domains, IP addresses, or CIDR ranges. One entry per line.',
            remove: 'Remove', cancel: 'Cancel', back: 'Back', next: 'Next', save: 'Apply All Changes', loading: 'Loading…',
            unavailable: 'Unavailable profile', useError: 'Select at least one profile. Remove unavailable profiles.',
            fromError: 'Select at least one device for this mode.',
            toError: 'Enter at least one destination.',
            'invalid-tunnel-settings': 'Check the profiles, client selection, and destination lists.',
            'tunnel-settings-changed': 'Settings changed in another session. Close and reopen the editor to review them.',
            'tunnel-profile-unavailable': 'A selected profile is unavailable. Reopen the editor to update the selection.',
            tooLarge: 'The destination lists exceed the size limit for one configuration.',
            check: 'Check configuration', checking: 'Checking…',
            checkDetails: 'Check details', checkCount: '{checked} of {total} profiles passed',
            checkMissing: 'Unavailable profiles: {profiles}', reviewProfiles: 'Review profiles',
            profileNumber: 'Profile', candidateValidated: 'Accepted by Xray',
            domainsCount: 'Domains', networksV4: 'IPv4 addresses and ranges', networksV6: 'IPv6 addresses and ranges',
            'tunnel-not-configured': 'Save the tunnel configuration first.',
            'tunnel-check-in-progress': 'A configuration check is in progress.',
            'no-valid-tunnel-profile': 'None of the selected profiles passed validation.',
            'xray-config-rejected': 'Xray rejected the configuration.',
            'xray-endpoint-denied': 'The REALITY server must use a public IP address outside the router’s local networks.',
            'xray-endpoint-unavailable': 'Could not resolve or route to the REALITY server.',
            'xray-unavailable': 'Xray is unavailable.',
            'probe-timeout': 'The check timed out.',
            start: 'Connect', stop: 'Disconnect',
            stopped: 'Disconnected', connecting: 'Connecting…', connected: 'Connected',
            stopping: 'Disconnecting…', blocked: 'Direct access for protected traffic is blocked.',
            fallbackRestored: 'REALITY stopped. The router’s normal traffic policy is restored.',
            'stock-vpn-active': 'Disconnect the active tunnel in VPN Dashboard before starting REALITY.',
            'stock-vpn-unknown': 'The state of the stock VPN could not be verified.',
            'tunnel-runtime-unavailable': 'Tunnel control is unavailable.',
            'permission-denied': 'Sign in as the router administrator from this panel to manage REALITY.',
            'tunnel-network-unsupported': 'This network configuration is outside the supported IPv4 scope.',
            'tunnel-ipv6-protection-unsupported': 'Add a domain or IPv4 destination. Kill Switch blocks listed IPv6 destinations on this firmware.',
            'tunnel-protection-failed': 'REALITY could not apply or remove the saved Kill Switch rules.',
            'tunnel-protection-held': 'Disconnect the previous protected session before connecting again.',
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
            tunnel: 'Туннель', profilesTab: 'Подписки', title: 'Туннель REALITY', edit: 'Настроить туннель',
            options: 'Параметры', optionsTitle: 'Параметры туннеля REALITY', apply: 'Применить', killSwitch: 'Блокировка при сбое',
            killSwitchOn: 'При сбое REALITY трафик по правилам туннеля блокируется.',
            killSwitchOff: 'При сбое REALITY возвращается штатная политика роутера. Трафик может идти в обход REALITY.',
            optionsNext: 'Изменение вступит в силу при следующем подключении.',
            optionsError: 'Не удалось прочитать или сохранить параметры туннеля.',
            saved: 'Настройки туннеля сохранены.', empty: 'Выберите серверы, клиентов и назначения.',
            configOnly: 'Настройки сохраняются для REALITY. Запуск туннеля выполняется отдельно.',
            use: 'Профили', from: 'Откуда', to: 'Куда', profiles: 'Профили', selected: 'Выбранные профили',
            noSelected: 'Профили не выбраны.', noProfiles: 'Обновите подписку, чтобы загрузить серверы.',
            orderHint: 'Меняйте порядок подключения перетаскиванием или клавишами со стрелками.', removeProfile: 'Удалить профиль {name}',
            priority: 'Приоритет профиля {number}',
            serverAddress: 'Адрес сервера', serverPort: 'Порт сервера',
            filterProfiles: 'Поиск профилей', filterClients: 'Имя или MAC-адрес',
            clients: 'Источник трафика', all: 'Все клиенты LAN', include: 'Выбрать устройства', exclude: 'Исключить устройства',
            clientLoad: 'Список клиентов роутера недоступен. Можно указать MAC-адрес.',
            clientMACScope: 'Маршрут определяется MAC-адресом. Клиент может изменить этот адрес.',
            manualClient: 'MAC-адрес', addDevice: 'Добавить устройство', invalidMac: 'Введите MAC-адрес устройства.',
            targets: 'Выбор назначений', targetDescription: 'Через REALITY идёт только трафик к доменам и IP-адресам из списка.',
            allTargets: 'Все назначения', specifiedTargets: 'Список доменов и IP-адресов',
            allTargetsHint: 'У выбранных клиентов IPv4-трафик TCP и UDP идёт через REALITY. Доступ к роутеру и локальной сети сохраняется.',
            targetMode: 'Режим', targetManual: 'Вручную', targetURL: 'URL подписки', targetPrimary: 'Основной туннель',
            targetAddresses: { one: '{count} адрес', few: '{count} адреса', other: '{count} адресов' },
            targetTotal: 'Всего {count}', targetURLHint: 'Укажите HTTPS-ссылку на текстовый список с одним назначением на строку.',
            targetURLSaved: 'Оставьте поле пустым, чтобы сохранить текущую ссылку.', targetCheckURL: 'Проверить',
            targetURLValid: 'Подходящих назначений: {count}', targetManualName: 'Ручной список',
            targetURLAdded: 'Добавлено записей ({count})', targetURLRemoved: 'Удалено записей ({count})',
            targetURLApply: 'Примените изменения, чтобы сохранить этот список для следующего подключения.',
            'destination-list-review-required': 'Проверьте список назначений заново перед применением обновления.',
            targetPrimaryHint: 'При каждом подключении берёт список назначений туннеля с высшим приоритетом из панели VPN.',
            'primary-destinations-unavailable': 'Для основного туннеля нужен доступный список доменов и IP-адресов в панели VPN.',
            'invalid-destination-list': 'Введите непустой список доменов, IP-адресов или подсетей CIDR. Максимальный размер — 8 КиБ.',
            'invalid-source': 'Укажите HTTPS-ссылку на публичном домене.',
            'fetch-failed': 'Не удалось скачать список назначений по HTTPS.',
            'feed-too-large': 'Список назначений превышает допустимый размер.',
            'unexpected-http-status': 'Сервер списка назначений вернул ошибку.',
            'invalid-feed': 'Не удалось прочитать список назначений.',
            domains: 'Домены, IP-адреса или подсети CIDR. Одна запись на строку.',
            remove: 'Удалить', cancel: 'Отмена', back: 'Назад', next: 'Далее', save: 'Применить изменения', loading: 'Загрузка…',
            unavailable: 'Профиль недоступен', useError: 'Выберите хотя бы один профиль. Удалите недоступные профили.',
            fromError: 'Выберите хотя бы одно устройство для этого режима.',
            toError: 'Добавьте хотя бы одно назначение.',
            'invalid-tunnel-settings': 'Проверьте профили, выбор клиентов и списки назначений.',
            'tunnel-settings-changed': 'Настройки изменились в другом сеансе. Закройте и снова откройте мастер.',
            'tunnel-profile-unavailable': 'Один из выбранных профилей недоступен. Откройте мастер заново и проверьте выбор.',
            tooLarge: 'Списки назначений превышают допустимый размер одной конфигурации.',
            check: 'Проверить конфигурацию', checking: 'Проверка…',
            checkDetails: 'Результаты проверки', checkCount: 'Профилей прошли проверку: {checked} из {total}',
            checkMissing: 'Недоступные профили: {profiles}', reviewProfiles: 'Проверить выбор профилей',
            profileNumber: 'Профиль', candidateValidated: 'Xray принял конфигурацию',
            domainsCount: 'Домены', networksV4: 'IPv4-адреса и подсети', networksV6: 'IPv6-адреса и подсети',
            'tunnel-not-configured': 'Сначала сохраните настройки туннеля.',
            'tunnel-check-in-progress': 'Проверка конфигурации уже идёт.',
            'no-valid-tunnel-profile': 'Ни один выбранный профиль не прошёл проверку.',
            'xray-config-rejected': 'Xray отклонил конфигурацию.',
            'xray-endpoint-denied': 'Серверу REALITY нужен публичный IP-адрес за пределами локальных сетей роутера.',
            'xray-endpoint-unavailable': 'Не удалось определить адрес или маршрут до сервера REALITY.',
            'xray-unavailable': 'Xray недоступен.',
            'probe-timeout': 'Время проверки истекло.',
            start: 'Подключить', stop: 'Отключить',
            stopped: 'Отключён', connecting: 'Подключение…', connected: 'Подключён',
            stopping: 'Отключение…', blocked: 'Прямой выход для защищённого трафика заблокирован.',
            fallbackRestored: 'REALITY остановлен. Штатная политика роутера восстановлена.',
            'stock-vpn-active': 'Отключите активный туннель в VPN Dashboard перед запуском REALITY.',
            'stock-vpn-unknown': 'Не удалось определить состояние штатного VPN.',
            'tunnel-runtime-unavailable': 'Управление туннелем недоступно.',
            'permission-denied': 'Войдите в эту панель как администратор роутера, чтобы управлять REALITY.',
            'tunnel-network-unsupported': 'Настройки сети выходят за пределы поддерживаемого режима IPv4.',
            'tunnel-ipv6-protection-unsupported': 'Добавьте домен или IPv4-адрес. На этой прошивке Kill Switch блокирует IPv6-назначения из списка.',
            'tunnel-protection-failed': 'Не удалось применить или снять сохранённые правила блокировки REALITY.',
            'tunnel-protection-held': 'Отключите предыдущий защищённый сеанс перед новым подключением.',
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

    const wizardSteps = ['use', 'from', 'to'];
    const sourceModes = ['all', 'include', 'exclude'];
    const destinationModes = [['', 'targetManual'], ['url', 'targetURL'], ['primary', 'targetPrimary']];
    function countDestinations(lines) {
        return new Set(lines.map((line) => line.split('#', 1)[0].trim()).filter(Boolean)).size;
    }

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
                profileSearch: '', deviceSearch: '', manualMac: '',
                destinationText: '', initialDestinationText: '', destinationURL: '', urlCheck: null,
                deviceSelections: { include: [], exclude: [] }, checkResult: null, checkError: '', checking: false,
                checkExpanded: false,
                runtime: null, runBusy: false, runError: '', runTimer: null, runEpoch: 0, closed: false,
                options: null, savedKillSwitch: null,
            };
        },
        computed: {
            words() { return tunnelText[this.language]; },
            steps() { return wizardSteps.map((step) => ({ step, title: this.words[step] })); },
            catalogByKey() { return new Map(this.catalog.map((node) => [profileKey(node), node])); },
            targetSummary() {
                const { plan, words, language } = this;
                if (plan?.allTargets) return words.allTargets;
                if (plan?.destinationMode === 'primary') return words.targetPrimary;
                if (plan?.destinationMode === 'url') return words.targetURL;
                const count = countDestinations(list(plan?.lists).flatMap(({ enabled, destinations }) =>
                    enabled ? destinations.split('\n') : []));
                const form = new Intl.PluralRules(language).select(count);
                return (words.targetAddresses[form] || words.targetAddresses.other).replace('{count}', count);
            },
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
                const stopping = this.runtime.protectionHeld || ['connecting', 'connected', 'blocked'].includes(this.runtime.state);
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
                this.checkExpanded = false;
                try {
                    this.checkResult = (await this.request('check_tunnel')).update;
                } catch (error) {
                    this.checkError = this.words[error.message] || this.words.error;
                } finally {
                    this.checking = false;
                }
            },
            async openOptions() {
                if (this.options) return;
                const options = { visible: true, enabled: null, saving: false, error: '' };
                this.options = options;
                try {
                    const { killSwitch } = await this.request('tunnel_options');
                    if (typeof killSwitch !== 'boolean') throw new Error('optionsError');
                    options.enabled = killSwitch;
                    if (this.options === options) this.savedKillSwitch = killSwitch;
                } catch (error) {
                    options.error = this.words[error.message] || this.words.optionsError;
                }
            },
            async applyOptions() {
                const options = this.options;
                if (options.saving || typeof options.enabled !== 'boolean') return;
                options.saving = true;
                options.error = '';
                try {
                    const { killSwitch } = await this.request('set_kill_switch', { enabled: options.enabled });
                    if (killSwitch !== options.enabled) throw new Error('optionsError');
                    this.savedKillSwitch = killSwitch;
                    options.visible = false;
                } catch (error) {
                    options.error = this.words[error.message] || this.words.optionsError;
                } finally {
                    options.saving = false;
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
                draft.allTargets = Boolean(draft.allTargets);
                draft.destinationMode = draft.destinationMode || '';
                this.initialDestinationText = draft.lists.filter(({ enabled }) => enabled).map(({ destinations }) => destinations).join('\n');
                this.destinationText = this.initialDestinationText;
                this.destinationURL = '';
                this.urlCheck = null;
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
            close() { this.visible = false; this.destinationURL = ''; this.urlCheck = null; },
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
            changeDestinationMode(mode) {
                this.draft.destinationMode = mode;
                this.urlCheck = null;
                this.error = '';
            },
            async checkDestinationURL() {
                if (this.saving || this.urlCheck?.pending) return;
                const check = { pending: true, destinations: 0, review: null, error: '' };
                this.urlCheck = check;
                this.error = '';
                try {
                    const result = await this.request('check_destination_url', { source: this.destinationURL.trim() });
                    check.destinations = result.destinations;
                    check.review = result.destinationReview;
                } catch (error) {
                    check.error = this.words[error.message] || this.words.error;
                } finally {
                    check.pending = false;
                }
            },
            validateStep(step) {
                if (step === 'use' && (!this.draft.profiles.length || this.draft.profiles.some((profile) => !this.catalogByKey.has(profileKey(profile))))) {
                    return this.words.useError;
                }
                if (step === 'from' && this.draft.source.mode !== 'all' && !this.draft.source.devices.length) {
                    return this.words.fromError;
                }
                if (step === 'to') {
                    if (this.draft.allTargets) return '';
                    const target = this.draft.destinationMode;
                    if (!target && !this.destinationText.trim()) return this.words.toError;
                    if (target === 'url' && !this.draft.urlConfigured && !this.destinationURL.trim()) return this.words['invalid-source'];
                }
                return '';
            },
            next() {
                const error = this.validateStep(this.step);
                if (error) { this.error = error; return; }
                this.goTo(wizardSteps[wizardSteps.indexOf(this.step) + 1]);
            },
            async save() {
                if (this.saving || this.catalogLoading || this.catalogError || this.urlCheck?.pending) return;
                for (const step of wizardSteps) {
                    const error = this.validateStep(step);
                    if (error) { this.step = step; this.error = error; return; }
                }
                const { mode, devices } = this.draft.source;
                const plan = { ...this.draft, source: mode === 'all' ? { mode } : { mode, devices } };
                if (!plan.allTargets && !plan.destinationMode && this.destinationText !== this.initialDestinationText) {
                    const existing = plan.lists.find(({ enabled }) => enabled);
                    plan.lists = [{ name: existing?.name || this.words.targetManualName, enabled: true,
                        destinations: this.destinationText }, ...plan.lists.filter(({ enabled }) => !enabled)];
                }
                const params = { plan };
                if (!plan.allTargets && plan.destinationMode === 'url') {
                    const source = this.destinationURL.trim();
                    const snapshot = this.urlCheck?.review?.snapshot;
                    if (source) params.source = source;
                    if (snapshot) params.destinationSnapshot = snapshot;
                }
                if (new TextEncoder().encode(JSON.stringify({ ...params, action: 'save_tunnel_plan' })).length > 16384) {
                    this.step = 'to';
                    this.error = this.words.tooLarge;
                    return;
                }
                this.saving = true;
                this.error = '';
                try {
                    this.plan = (await this.request('save_tunnel_plan', params)).plan;
                    this.notice = this.words.saved;
                    this.checkResult = null;
                    this.checkError = '';
                    this.close();
                } catch (error) {
                    if (params.destinationSnapshot) this.urlCheck = null;
                    if (plan.destinationMode && error.message !== 'tunnel-settings-changed' && error.message !== 'tunnel-profile-unavailable') this.step = 'to';
                    this.error = this.words[error.message] || this.words.error;
                } finally {
                    this.saving = false;
                }
            },
            moveProfile(event, index) {
                if (event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
                event.preventDefault();
                const profiles = [...this.draft.profiles];
                const target = index + (event.key === 'ArrowUp' ? -1 : 1);
                if (target < 0 || target >= profiles.length) return;
                const handle = event.currentTarget;
                const [profile] = profiles.splice(index, 1);
                profiles.splice(target, 0, profile);
                this.draft.profiles = profiles;
                this.$nextTick(() => handle.focus());
            },
            renderUse(h) {
                const words = this.words;
                const profiles = this.draft.profiles;
                const keys = profiles.map(profileKey);
                const providers = [...new Set(this.catalog.map(({ subscription }) => subscription))];
                const query = this.profileSearch.trim().toLowerCase();
                const found = this.catalog.filter((profile) => [profile.name, profile.host, profile.subscription]
                    .some((value) => String(value || '').toLowerCase().includes(query)));
                const rows = found.map((profile) => h('GlCheckbox', {
                    key: profileKey(profile), props: { value: profileKey(profile) },
                }, [
                    h('span', { class: 'gr-wizard-option' }, [
                        h('span', profile.name),
                        h('small', [providers.length > 1 ? profile.subscription : '', nodeAddress(profile)].filter(Boolean).join(' · ')),
                    ]),
                ]));
                return h('div', { class: 'gr-wizard-columns' }, [
                    h('div', { class: 'gr-wizard-catalog' }, [
                        h('h3', providers.length === 1 ? providers[0] : words.profiles),
                        h('gl-search-input', {
                            attrs: { placeholder: words.filterProfiles },
                            on: { input: (value) => { this.profileSearch = value; } },
                            props: { value: this.profileSearch },
                        }),
                        this.catalogLoading ? h('p', words.loading) : null,
                        this.catalogError ? h('p', { attrs: { role: 'alert' } }, this.catalogError) : null,
                        !this.catalogLoading && !this.catalogError && !this.catalog.length ? h('p', words.noProfiles) : null,
                        h('GlCheckboxGroup', {
                            props: { value: keys, min: 'min(100%, 160px)', limitMax: 32 },
                            on: { input: this.selectProfiles },
                        }, rows),
                    ]),
                    h('aside', { class: 'gr-wizard-selected', attrs: { 'aria-label': words.selected } }, [
                        h('h3', [
                            words.selected + ' (' + profiles.length + ')',
                            h('span', { class: 'iconfont icon-info', attrs: { title: words.orderHint, 'aria-hidden': 'true' } }),
                        ]),
                        profiles.length ? h('GlDraggableSort', {
                            class: 'gr-wizard-order', props: { list: profiles, tag: 'ol' },
                            on: { change: (order) => { this.draft.profiles = order; } },
                        }, profiles.map((profile, index) => {
                            const key = profileKey(profile);
                            const node = this.catalogByKey.get(key);
                            const name = node?.name || (this.catalogLoading ? words.loading : words.unavailable);
                            const address = node ? nodeAddress(node) : '';
                            return h('li', { key }, [
                                iconButton(h, 'icon-collapse', words.orderHint, undefined, {
                                    class: 'sort-handle', on: { keydown: (event) => this.moveProfile(event, index) },
                                }),
                                h('span', { class: 'gr-wizard-option' }, [
                                    h('span', { attrs: { title: name } }, name),
                                    address ? h('small', { attrs: { title: address } }, address) : null,
                                ]),
                                iconButton(h, 'icon-delete', words.removeProfile.replace('{name}', () => name),
                                    () => this.selectProfiles(keys.filter((item) => item !== key))),
                            ]);
                        })) : h('p', words.noSelected),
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
                        h('p', words.clientMACScope),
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
                const mode = this.draft.destinationMode;
                const allTargets = this.draft.allTargets;
                return h('div', { class: 'gr-destinations' }, [
                    h('h3', words.targets),
                    h('GlToggle', { class: 'gr-target-select', props: { value: allTargets ? 'all' : 'specified', disabled: this.saving },
                        on: { input: (value) => { this.draft.allTargets = value === 'all'; this.error = ''; } } }, [
                        h('GlToggleItem', { props: { value: 'all', label: words.allTargets } }),
                        h('GlToggleItem', { props: { value: 'specified', label: words.specifiedTargets } }),
                    ]),
                    h('gl-tips', { props: { state: 'info', tips: allTargets ? words.allTargetsHint : words.targetDescription } }),
                    !allTargets ? h('div', { class: 'gr-destination-mode' }, [
                        h('span', { attrs: { id: 'gr-destination-mode' } }, words.targetMode),
                        h('div', { class: 'gr-destination-choices', attrs: { role: 'radiogroup', 'aria-labelledby': 'gr-destination-mode' } },
                            destinationModes.map(([value, label]) => h('GlRadio', {
                                key: label, props: { label: value, value: mode, disabled: this.saving },
                                attrs: { role: 'radio', 'aria-checked': String(value === mode), tabindex: this.saving ? -1 : 0 },
                                on: { input: this.changeDestinationMode },
                                nativeOn: { keydown: (event) => {
                                    if (event.key !== ' ' && event.key !== 'Enter') return;
                                    event.preventDefault();
                                    if (!this.saving) this.changeDestinationMode(value);
                                } },
                            }, words[label]))),
                    ]) : null,
                    !allTargets && mode === '' ? this.renderManualDestinations(h) : null,
                    !allTargets && mode === 'url' ? this.renderDestinationURL(h) : null,
                    !allTargets && mode === 'primary' ? h('p', { class: 'gr-destination-hint' }, words.targetPrimaryHint) : null,
                ]);
            },
            renderManualDestinations(h) {
                const words = this.words;
                const lines = this.destinationText.split('\n');
                const count = countDestinations(lines);
                return h('div', [
                    h('p', { class: 'gr-destination-total' }, words.targetTotal.replace('{count}', count)),
                    h('div', { class: 'gr-destination-editor' }, [
                        h('div', { ref: 'destinationLines', class: 'gr-destination-lines', attrs: { 'aria-hidden': 'true' } },
                            [h('pre', lines.map((_, index) => index + 1).join('\n'))]),
                        h('textarea', {
                            attrs: { wrap: 'off', 'aria-label': words.domains, readonly: this.saving, spellcheck: 'false' },
                            domProps: { value: this.destinationText },
                            on: {
                                input: (event) => { this.destinationText = event.target.value; this.error = ''; },
                                scroll: (event) => { this.$refs.destinationLines.scrollTop = event.target.scrollTop; },
                            },
                        }),
                    ]),
                ]);
            },
            renderDestinationURL(h) {
                const words = this.words;
                const check = this.urlCheck;
                const review = check?.review;
                const changes = [['added', words.targetURLAdded], ['removed', words.targetURLRemoved]];
                return h('div', [
                    h('div', { class: 'gr-destination-url' }, [
                        h('label', { attrs: { for: 'gr-destination-url' } }, words.targetURL),
                        h('div', { class: 'gr-destination-url-input' }, [
                            h('el-input', {
                                props: { type: 'password', showPassword: true, value: this.destinationURL, disabled: this.saving },
                                attrs: { id: 'gr-destination-url', placeholder: 'https://example.com/list.txt', autocomplete: 'new-password', maxlength: 4096 },
                                on: { input: (value) => { this.destinationURL = value; this.urlCheck = null; this.error = ''; } },
                            }),
                            actionButton(h, check?.pending ? words.checking : words.targetCheckURL, this.checkDestinationURL,
                                this.saving || check?.pending || (!this.destinationURL.trim() && !this.draft.urlConfigured)),
                        ]),
                    ]),
                    h('p', { class: 'gr-destination-hint' }, this.draft.urlConfigured ? words.targetURLSaved : words.targetURLHint),
                    check?.error ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, check.error) : null,
                    check?.destinations ? h('p', { attrs: { role: 'status' } }, words.targetURLValid.replace('{count}', check.destinations)) : null,
                    ...changes.map(([key, title]) => review?.[key]?.length ? h('details', { class: 'gr-destination-review', key }, [
                        h('summary', title.replace('{count}', review[key].length)),
                        h('ul', review[key].map((entry) => h('li', { key: entry }, entry))),
                    ]) : null),
                    review ? h('p', { class: 'gr-destination-hint' }, words.targetURLApply) : null,
                ]);
            },
            renderWizard(h) {
                const words = this.words;
                const index = wizardSteps.indexOf(this.step);
                const last = index === wizardSteps.length - 1;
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
                }, [
                    h('div', { class: 'gr-wizard-body' }, [
                        h('gl-steps', {
                            class: 'gr-wizard-steps',
                            props: { steps: this.steps, step: this.step, stepKey: 'step', allowClickStep: !this.saving,
                                defaultSucess: Boolean(this.draft.revision) },
                            on: { change: this.goTo },
                            scopedSlots: { title: ({ data }) => h('span', data.title) },
                        }),
                        this.error ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.error) : null,
                        body(h),
                    ]),
                    h('footer', { class: 'gr-wizard-footer', slot: 'footer', key: this.step }, [
                        actionButton(h, words.cancel, this.close, this.saving),
                        h('div', { class: 'gr-wizard-navigation' }, [
                            index > 0 ? actionButton(h, words.back, () => this.goTo(wizardSteps[index - 1]), this.saving) : null,
                            !last ? actionButton(h, words.next, this.next, this.saving || index === 0 && (this.catalogLoading || this.catalogError),
                                this.draft.revision ? 'default' : 'primary') : null,
                            last || this.draft.revision ? actionButton(h, words.save, this.save,
                                this.saving || this.catalogLoading || this.catalogError || this.urlCheck?.pending, 'primary') : null,
                        ]),
                    ]),
                ]);
            },
            renderCheck(h) {
                const words = this.words;
                const result = this.checkResult;
                const report = result?.tunnel;
                if (this.checkError) return h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.checkError);
                if (!report || report.revision !== this.plan?.revision) return null;
                const missing = report.attempts.filter(({ state }) => state === 'unavailable');
                const checked = report.attempts.filter(({ state }) => state === 'checked').length;
                const specificError = result.error && result.error !== 'no-valid-tunnel-profile';
                return h('div', { class: 'gr-check-result' }, [
                    h('p', { attrs: { role: 'status' } }, specificError
                        ? words[result.error] || words.error : words.checkCount.replace('{checked}', checked).replace('{total}', report.profiles)),
                    missing.length ? h('div', [
                        h('p', words.checkMissing.replace('{profiles}', missing.map(({ priority }) => priority).join(', '))),
                        actionButton(h, words.reviewProfiles, () => this.openEditor('use')),
                    ]) : null,
                    h('GlCollapse', {
                        class: 'gr-disclosure',
                        props: { name: 'check-details', value: this.checkExpanded ? ['check-details'] : [], chevronPosition: 'right' },
                        on: { input: (open) => { this.checkExpanded = open.length > 0; } },
                    }, [
                        h('button', { slot: 'title', class: 'gr-disclosure-toggle',
                            attrs: { type: 'button', 'aria-expanded': String(this.checkExpanded), 'aria-controls': 'gr-check-details' } }, words.checkDetails),
                        h('div', { class: 'gr-check-details', attrs: { id: 'gr-check-details' } }, [
                            h('ul', report.attempts.filter(({ state }) => state !== 'unavailable').map((attempt) => h('li', { key: attempt.priority }, [
                                words.profileNumber + ' ' + attempt.priority + ' · ',
                                attempt.error ? words[attempt.error] || words.error : words.candidateValidated,
                            ]))),
                            h('p', report.allTargets ? words.allTargets : [words.domainsCount + ' ' + report.domains,
                                words.networksV4 + ' ' + report.ipv4, words.networksV6 + ' ' + report.ipv6].join(' · ')),
                        ]),
                    ]),
                ]);
            },
            renderOptions(h) {
                const { options, words } = this;
                const ready = typeof options.enabled === 'boolean';
                return h('el-dialog', {
                    class: 'gr-tunnel-options',
                    attrs: { title: words.optionsTitle, visible: options.visible, 'show-close': false,
                        'close-on-click-modal': false, 'before-close': (done) => { if (!options.saving) done(); } },
                    on: {
                        'update:visible': (visible) => { options.visible = visible; },
                        closed: () => { if (!options.visible) this.options = null; },
                    },
                }, [
                    h('div', { class: 'dialog-main' }, [
                        options.error ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, options.error) : null,
                        ready ? h('div', { class: 'gr-kill-switch-row' }, [
                            h('div', [
                                h('span', { attrs: { id: 'gr-kill-switch-label' } }, words.killSwitch),
                                h('p', { attrs: { id: 'gr-kill-switch-hint' } },
                                    options.enabled ? words.killSwitchOn : words.killSwitchOff),
                            ]),
                            h('div', {
                                class: 'gr-kill-switch-control',
                                attrs: { role: 'switch', 'aria-checked': String(options.enabled), 'aria-disabled': String(options.saving),
                                    'aria-labelledby': 'gr-kill-switch-label',
                                    'aria-describedby': 'gr-kill-switch-hint',
                                    tabindex: options.saving ? -1 : 0 },
                                on: { keydown: (event) => {
                                    if (event.key !== ' ' && event.key !== 'Enter') return;
                                    event.preventDefault();
                                    if (!options.saving && !event.repeat) options.enabled = !options.enabled;
                                } },
                            }, [h('gl-switch', {
                                props: { value: options.enabled, size: 'small', disabled: options.saving },
                                attrs: { 'aria-hidden': 'true' },
                                on: { input: (enabled) => { options.enabled = enabled; } },
                            })]),
                        ]) : !options.error ? h('p', { attrs: { role: 'status' } }, words.loading) : null,
                        ready ? h('p', { class: 'gr-options-next' }, words.optionsNext) : null,
                    ]),
                    h('div', { slot: 'footer', class: 'gr-options-footer' }, [
                        actionButton(h, words.cancel, () => { options.visible = false; }, options.saving),
                        actionButton(h, words.apply, this.applyOptions, !ready || options.saving || options.enabled === this.savedKillSwitch, 'primary'),
                    ]),
                ]);
            },
        },
        render(h) {
            const words = this.words;
            const plan = this.plan;
            const selectedCount = list(plan?.profiles).length;
            const runtime = this.runtime;
            const state = runtime?.state;
            const fallbackRestored = runtime?.error === 'tunnel-interrupted' && runtime.killSwitch === false;
            const endpointError = state === 'blocked' && ['xray-endpoint-denied', 'xray-endpoint-unavailable'].includes(runtime.error)
                ? words[runtime.error] : '';
            const status = state === 'error'
                ? (fallbackRestored ? words.fallbackRestored : words[runtime.error] || words.runError)
                : [words[state], endpointError].filter(Boolean).join(' ');
            const active = state === 'connected' ? runtime.activeProfile : null;
            const canStop = runtime?.protectionHeld || ['connecting', 'connected', 'blocked'].includes(state);
            const canConfigure = Boolean(plan);
            const powerLabel = canStop ? words.stop : words.start;
            const powerDisabled = this.runBusy || state === 'stopping' || runtime?.error === 'tunnel-cleanup-failed' ||
                (!canStop && !plan?.revision);
            const configStep = (step, value) => h('button', {
                class: 'gr-config-step', attrs: { type: 'button', 'aria-label': words[step] + ' ' + value },
                on: { click: () => this.openEditor(step) },
            }, [h('span', words[step]), h('strong', value)]);
            const metric = (label, value) => h('div', [h('dt', label), h('dd', String(value))]);
            return h('section', { class: 'gr-tunnel', attrs: { 'aria-label': words.tunnel } }, [
                h('gl-card', { class: ['gr-tunnel-card', state && 'gr-state-' + state] }, [
                    h('header', { class: 'gr-tunnel-header' }, [
                        canStop && runtime.priority ? h('span', words.priority.replace('{number}', runtime.priority)) : null,
                        (state === 'connected' || state === 'blocked') && runtime.killSwitch === true
                            ? h('span', { class: 'gr-kill-switch-tag' }, words.killSwitch) : null,
                        iconButton(h, 'icon-setting', words.options, this.openOptions),
                    ]),
                    h('div', { class: 'gr-tunnel-connection' }, [
                        h('h2', words.title),
                        runtime ? h('gl-button', {
                            class: 'gr-tunnel-power', props: { disabled: powerDisabled },
                            attrs: { type: 'button', 'aria-label': powerLabel, title: powerLabel },
                            on: { click: this.controlRuntime },
                        }, [h('span', { class: 'gr-tunnel-power-face', attrs: { 'aria-hidden': 'true' } }, [
                            h('span', { class: 'iconfont icon-power-switch' }),
                        ])]) : null,
                        runtime ? h('p', { class: 'gr-tunnel-status', attrs: { role: state === 'error' ? 'alert' : 'status' } },
                            status) : null,
                    ]),
                    selectedCount ? h('div', { class: 'gr-tunnel-config' }, [
                        h('div', { class: 'gr-tunnel-routes' }, [configStep('from', words[plan.source.mode]), configStep('to', this.targetSummary)]),
                        h('button', {
                            class: 'gr-tunnel-profile', attrs: { type: 'button' }, on: { click: () => this.openEditor('use') },
                        }, [
                            h('span', { class: 'iconfont icon-vpn', attrs: { 'aria-hidden': 'true' } }),
                            h('span', { class: 'gr-tunnel-profile-name' }, active
                                ? [h('span', active.subscription), h('small', active.name)]
                                : [h('span', words.selected + ' (' + selectedCount + ')')]),
                        ]),
                    ]) : null,
                    active?.host || active?.port ? h('dl', { class: 'gr-tunnel-metrics' }, [
                        active.host ? metric(words.serverAddress, active.host) : null,
                        active.port ? metric(words.serverPort, active.port) : null,
                    ]) : null,
                    this.runError ? h('p', { class: 'gr-error', attrs: { role: 'alert' } }, this.runError) : null,
                    plan && !runtime ? h('p', { class: 'gr-tunnel-note' }, words.configOnly) : null,
                    canStop && runtime.revision !== plan?.revision ? h('p', { class: 'gr-tunnel-note' }, words.changesPending) : null,
                    canStop && this.savedKillSwitch !== null && typeof runtime.killSwitch === 'boolean' && runtime.killSwitch !== this.savedKillSwitch
                        ? h('p', { class: 'gr-tunnel-note' }, words.optionsNext) : null,
                    this.loadError ? h('p', { attrs: { role: 'alert' } }, this.loadError) : null,
                    this.notice ? h('p', { attrs: { role: 'status' } }, this.notice) : null,
                    !plan && !this.loadError ? h('p', words.loading) : null,
                    canConfigure && !selectedCount ? h('p', words.empty) : null,
                    canConfigure ? h('div', { class: 'gr-tunnel-actions' }, [selectedCount
                        ? actionButton(h, this.checking ? words.checking : words.check, this.checkConfiguration, this.checking)
                        : actionButton(h, words.edit, () => this.openEditor('use'), false, 'primary')]) : null,
                    this.renderCheck(h),
                ]),
                this.draft ? this.renderWizard(h) : null,
                this.options ? this.renderOptions(h) : null,
            ]);
        },
    };

    return {
        name: 'glinet-reality',
        data() {
            return { entries: [], loading: true, busy: '', message: '', failed: false, form: null, drawerVisible: false, serverList: null, page: 'tunnel' };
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
                return ['gl-button', 'gl-drawer', 'gl-card', 'gl-steps', 'gl-search-input', 'gl-switch', 'gl-tips', 'ElDialog', 'el-input', 'GlRadio',
                    'GlToggle', 'GlToggleItem', 'GlCheckbox', 'GlCheckboxGroup', 'GlDraggableSort', 'GlCollapse']
                    .every((name) => Boolean(components?.[name]));
            },
        },
        created() {
            if (this.nativeControlsAvailable) this.load();
        },
        mounted() {
            const link = document.createElement('link');
            link.rel = 'stylesheet';
            link.href = viewStylesheet;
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
                const current = this.serverList?.id === id ? this.serverList : null;
                const panel = { id, page: current?.page ?? null, offset, pending: true, error: '' };
                this.serverList = panel;
                try {
                    panel.page = (await this.request('profiles', { id, offset })).profiles;
                } catch (error) {
                    panel.error = this.words[error.message] || this.words['operation-failed'];
                } finally {
                    panel.pending = false;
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
                const formId = 'gr-subscription-form';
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
                }, [
                    h('form', {
                        class: 'gr-subscription-form', attrs: { id: formId, autocomplete: 'off' }, on: { submit: this.save },
                    }, [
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
                    h('footer', { slot: 'footer', class: 'gr-subscription-footer' }, [
                        actionButton(h, words.cancel, this.closeForm, this.busy),
                        h('gl-button', { props: { type: 'primary', disabled: Boolean(this.busy) },
                            attrs: { type: 'submit', form: formId } }, words.save),
                    ]),
                ]);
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
                        button(words.refresh, () => this.act('refresh', { id: entry.id }), disabled || !entry.enabled),
                        button(words.edit, () => this.edit(entry)),
                        button(entry.enabled ? words.pause : words.resume, () => this.act('set_enabled', { id: entry.id, enabled: !entry.enabled })),
                        button(words.rollback, () => this.act('rollback', { id: entry.id }), disabled || !entry.previousProfiles),
                        button(words.remove, () => this.remove(entry)),
                    ]),
                    available ? h('GlCollapse', {
                        class: 'gr-server-section gr-disclosure',
                        props: { name: entry.id, value: servers ? [entry.id] : [], chevronPosition: 'right' },
                        on: { input: (open) => { if (open.length) this.showServers(entry.id, 0); else this.serverList = null; } },
                    }, [
                        h('button', {
                            slot: 'title', class: 'gr-disclosure-toggle',
                            attrs: { type: 'button', 'aria-expanded': String(Boolean(servers)), 'aria-controls': 'gr-servers-' + entry.id },
                        }, words.servers),
                        h('div', { class: 'gr-servers', attrs: { id: 'gr-servers-' + entry.id } }, servers ? [
                            servers.pending ? h('p', { attrs: { role: 'status' } }, words.loading) : null,
                            servers.error ? h('div', { class: 'gr-actions' }, [
                                h('p', { class: 'gr-error', attrs: { role: 'alert' } }, servers.error),
                                actionButton(h, words.retry, () => this.showServers(entry.id, servers.offset), disabled),
                            ]) : null,
                            servers.page ? this.renderServers(h, entry, servers.page, servers.pending || disabled) : null,
                        ] : []),
                    ]) : null,
                ]);
            },
            renderServers(h, entry, servers, disabled) {
                const words = this.words;
                const button = (label, action, disabled) => actionButton(h, label, action, disabled);
                if (!servers.total) return h('p', words.noServers);
                return h('div', [
                    h('ul', list(servers.nodes).map((node) => h('li', { key: node.id }, [
                        h('span', node.name || node.id.slice(0, 12)),
                        h('span', { class: 'gr-country' }, node.country || '—'),
                        button(words.excludeNode, () => this.exclude(entry, node), disabled),
                    ]))),
                    servers.total > servers.limit ? h('div', { class: 'gr-actions' }, [
                        button(words.previousPage, () => this.showServers(entry.id, servers.offset - servers.limit), disabled || servers.offset === 0),
                        h('span', (servers.offset + 1) + '–' + Math.min(servers.offset + servers.limit, servers.total) + ' / ' + servers.total),
                        button(words.nextPage, () => this.showServers(entry.id, servers.offset + servers.limit), disabled || servers.offset + servers.limit >= servers.total),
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
