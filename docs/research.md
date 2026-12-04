# Исследование совместимости

Проверено 3 декабря 2026 года для GL-MT6000 со штатной прошивкой 4.11.3.

## Прошивка и VPN Dashboard

SSH-аудит подтвердил OpenWrt 21.02-SNAPSHOT (`r15812+1103-46b6ee7ffc`), ядро Linux `5.4.238`, `aarch64_cortex-a53`, четыре ядра и `opkg`. Устройство `/dev/net/tun` присутствует. На момент проверки было доступно около 681 МиБ RAM и 6,74 ГиБ в overlay. Эта конфигурация согласуется с аппаратной платформой производителя. [Документация Flint 2](https://docs.gl-inet.com/router/en/4/user_guide/gl-mt6000/)

Штатный firewall работает через fw3 и `iptables` / `ip6tables` legacy. Хотя `nft` и модуль `nf_tables` установлены, первый снимок не показал таблицу `inet fw4`, а второй подтвердил действующие правила `iptables`. В обеих семьях используются правила с `0xf000`, в IPv4 задействованы, среди прочего, таблица `1002` и метки `0x2000/0xf000` и `0x8000/0xf000`. При проверке `disable_ipv6` был равен `1`. Зафиксированы четыре процесса `dnsmasq` и штатные компоненты установки DNS-меток. Прохождение IPv6 после его включения и ускорение надо проверять отдельными испытаниями.

На роутере есть `gl-sdk4-ui-vpndashboard`, `gl-sdk4-vpn-client`, `gl-sdk4-vpn-policy` и зарегистрированные пакеты WireGuard, AmneziaWG и OpenVPN. Штатный пункт Dashboard задан в `/usr/share/oui/menu.d/vpndashboard.json`. Его приложение из `/www/views` обращается к OUI RPC `vpn-client`. В обоих компонентах обнаружены `get_tunnel`, `add_tunnel` и `set_tunnel`. Установка экземпляров, переключение и политика принадлежат `gl-sdk4-vpn-client`, в списке файлов которого присутствуют `/etc/config/route_policy`, `setup_instance`, `tunnel-switch.sh`, `dns_mark_ctl.lua` и валидатор `/usr/share/gl-validator.d/vpn-client.lua`. `vpn-client` обнаружен как модуль OUI. В списке объектов `ubus` отдельного объекта с таким именем не было.

Документированный Dashboard применяет правила From/To в порядке приоритета. Несколько профилей переключаются внутри одной группы. Группы не переключаются друг на друга, а при отказе совпавшего туннеля поведение зависит от его Kill Switch и All Other Traffic. Установка отдельного штатного и отдельного REALITY-туннеля сама по себе не даёт межпротокольный failover. [Документация VPN Dashboard](https://docs.gl-inet.com/router/en/4/interface_guide/vpn_dashboard/)

Публичный OpenWrt-форк и репозиторий `gl-feeds` производителя доступны для анализа. В просмотренных источниках нет документированной регистрации нового VPN-протокола в Dashboard. В теме, указанной в ТЗ, пользователи просят такую поддержку. Из этого пока нельзя заключить, что любой нативный адаптер невозможен. Следующее подтверждение — проверка штатного валидатора, диспетчеризации `setup_instance` и способа регистрации интерфейса. [GL.iNet OpenWrt](https://github.com/gl-inet/openwrt) · [gl-feeds](https://github.com/gl-inet/gl-feeds) · [обсуждение поддержки REALITY](https://forum.gl-inet.com/t/vless-reality-support-in-gl-inet-ui/73050)

## Совместимые профили

Для прогона используется подписка, которая возвращает VLESS-ссылки в TXT или Base64. При импорте сохраняются параметры SNI, отпечатка и режима Vision. На каждого выбранного кандидата выполняется реальный HTTPS-запрос через временный SOCKS. Действующие ссылки подписок и содержимое профилей хранятся отдельно от отчётов. [VLESS в Xray](https://xtls.github.io/en/config/outbounds/vless.html)

## Сравнение VPN-ядер

| Критерий | Xray-core 26.11.9 | sing-box 1.14.7 |
| --- | --- | --- |
| VLESS, REALITY, Vision | Нативная реализация. Документированы RAW, XHTTP и gRPC для REALITY | VLESS, REALITY и `xtls-rprx-vision` документированы. Совместимость с конкретными дополнительными полями проверяется на профиле |
| TCP, UDP, IPv4, IPv6 | Поддержка TCP и UDP, доменов и обоих семейств IP. Для Vision отдельно проверяется UDP/443 | Поддержка TCP и UDP, XUDP по умолчанию, TUN для двух семейств. QUIC и DNS проверяются отдельно |
| Изолированная работа | Локальный SOCKS, TUN, прозрачное проксирование с внешней политикой ОС | Локальный SOCKS, TUN и TProxy. Встроенный `auto_redirect` рассчитан на nftables и вносит правила в fw4 |
| Управление | gRPC для исходящих подключений, правил, балансировщиков и счётчиков. Observatory для результатов проб | Clash API, Selector и URLTest. Переключение в загруженном списке и полное обновление списка рассматриваются отдельно |
| Смена конфигурации | API позволяет менять исходящие подключения и правила. Атомарность перехода для нескольких API-операций надо проверять | Selector меняет сервер из текущего списка. Процедуру смены состава серверов надо проверять с конкретной версией |
| Архив для Flint 2 | 15 231 921 байт, ARM64 | 30 066 284 байта, ARM64 musl |
| Лицензия | MPL-2.0 | GPL-3.0-or-later |
| Flint 2 с рабочим профилем | Ещё нужны проверка ARM64 на роутере и реальный профиль | Ещё нужны проверка ARM64 на роутере и реальный профиль |

Таблица описывает документированные возможности и опубликованные размеры архивов. Производительность, объём памяти, задержка и фактический размер установленного набора на роутере пока не измерены. [Xray VLESS](https://xtls.github.io/en/config/outbounds/vless.html) · [Xray REALITY](https://xtls.github.io/en/config/transports/reality.html) · [Xray TUN](https://xtls.github.io/en/config/inbounds/tun.html) · [Xray API](https://xtls.github.io/en/config/api.html) · [Xray 26.11.9](https://github.com/XTLS/Xray-core/releases/tag/v26.11.9) · [sing-box VLESS](https://sing-box.sagernet.org/configuration/outbound/vless/) · [sing-box TLS](https://sing-box.sagernet.org/configuration/shared/tls/) · [sing-box TUN](https://sing-box.sagernet.org/configuration/inbound/tun/) · [sing-box Clash API](https://sing-box.sagernet.org/configuration/experimental/clash-api/) · [sing-box 1.14.7](https://github.com/SagerNet/sing-box/releases/tag/v1.14.7)

Локальный прогон с рабочей подпиской на Windows подтвердил успешный HTTPS-запрос через оба ядра с одного действующего сервера. В том же прогоне два других сервера не обеспечили проверяемый ответ. На Flint 2 прошёл запуск Xray для проверки версии. Обычная ARM64-сборка sing-box завершилась при запуске. Анализ ELF подтвердил зависимость этой сборки от загрузчика glibc. Для повтора скачана и проверена официальная статическая сборка ARM64 musl. Для окончательного выбора нужны результаты HTTPS на Flint 2 и отдельные испытания UDP, IPv6, failover и нагрузки. [Релиз sing-box 1.14.7](https://github.com/SagerNet/sing-box/releases/tag/v1.14.7)

## Готовые решения OpenWrt

- **reality-vpn-glinet-universal** на момент просмотра публиковал `2.0.0-beta.2` и использовал sing-box 1.14.4. Отдельная карточка в штатном меню подтверждает возможность варианта C в SDK4. Установщик пишет в `/etc/sing-box` и системные файлы autostart, добавляет задания root cron и может перезапустить штатный nginx. Установщик подключает дополнительную LAN-панель HTTP с проверкой пароля через `/etc/shadow`. Проверка исходников выявила обновление с подвижной ветки `main` и жёстко заданные таблицы и приоритеты. Документация проекта отдельно отмечает IPv4-only TUN в бета-версии и незавершённое тестирование на физическом Flint 2. Поэтому используется как архитектурный ориентир для OUI и обновлений. Код проекта пока не заимствован, сторонний установщик не запускался. [Репозиторий и MIT-лицензия](https://github.com/mxt96/reality-vpn-glinet-universal) · [установщик](https://github.com/mxt96/reality-vpn-glinet-universal/blob/main/install.sh) · [вкладка SDK4](https://github.com/mxt96/reality-vpn-glinet-universal/tree/main/sdk4-tab) · [документация тестов](https://github.com/mxt96/reality-vpn-glinet-universal/blob/main/docs/TESTING.md)
- **Podkop** полезен как пример policy routing с sing-box. Актуальная документация описывает зависимости для новых версий OpenWrt и оговаривает даже использование на 23.05. Поддержка штатного GL.iNet 21.02 с fw3 и интеграция в его Dashboard не подтверждены. [Установка Podkop](https://podkop.net/docs/install/) · [исходники](https://github.com/itdoginfo/podkop)
- **Mihomo** предоставляет VLESS/REALITY, группировку прокси и TUN. Релиз 1.19.34 публикует ARM64-архив. Совместимость с проверяемыми профилями на Flint 2 остаётся предметом отдельного прогона. [Документация VLESS](https://wiki.metacubex.one/en/config/proxies/vless/) · [релиз 1.19.34](https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34)
- **HomeProxy** предоставляет LuCI-интеграцию на ARM64 с sing-box. Она пригодна для сравнения схемы конфигурации и резервного интерфейса, если вариант C окажется несовместим с конкретной сборкой OUI. [Репозиторий HomeProxy](https://github.com/immortalwrt/homeproxy)

## Проверки до изменений

1. Проверить валидатор VPN и сценарии `setup_instance`, чтобы затем обосновать варианты A и B. Зафиксировать схему `/etc/config/route_policy` и подсчёт условий From и To без экспорта самих назначений.
2. Оценить вариант C с собственными именами OUI, меню и JavaScript, а также штатной сессией. Продумать обратимую регистрацию для конкретных хешей 4.11.3.
3. До установки проверить резервную копию и локальный откат. Для первого прогона использовать отдельный SOCKS на loopback без TUN и без изменений firewall, DNS, штатных правил и default route. Выбор ядра завершить после прогона фактического профиля и проверки трафика.
