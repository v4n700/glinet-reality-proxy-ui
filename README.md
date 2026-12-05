# REALITY PROXY для GL.iNet Flint 2

Независимый плагин прозрачного прокси для GL-MT6000 со штатной прошивкой 4.11.3. Подключает совместимые профили VLESS + REALITY через панель GL.iNet с раздельной маршрутизацией. Подписки загружаются по HTTPS в формате TXT или Base64.

В `preview19-4` исправлена передача правил в штатный nftables. На Flint 2 проверены установка и автоматический откат пары пакетов, переключение AmneziaWG → REALITY → AmneziaWG и работа Kill Switch для выбранного назначения на проводном клиенте. Проверка RPC со стороны WAN отложена. [Предрелиз и подписанные пакеты](https://github.com/v4n700/glinet-reality-proxy-ui/releases/tag/v0.1.0-preview19-4)

Для первого рабочего пути используется Xray-core и адаптируется генератор PassWall2. Полный пакет PassWall2 требует отдельной проверки взаимодействия с fw3, штатными DNS и VPN-метками Flint 2. Исходный код интеграции подготовлен под GPL-3.0-only. [Лицензия](LICENSE) · [Сторонние компоненты](THIRD_PARTY_NOTICES.md)

- [Исследование совместимости и вариантов интеграции](docs/research.md)
- [Архитектура первого изолированного этапа](docs/architecture.md)
- [Аудит и переиспользование upstream](UPSTREAM.md)
- [Сбор сведений о роутере по SSH](audit/README.md)
- [Резервная копия и проверка целостности](safety/README.md)
- [Изолированные проверки VPN-ядер](lab/README.md)
- [Менеджер подписок](manager/README.md)
- [Вкладка REALITY PROXY](oui/README.md)
- [Пакеты и штатный менеджер Plug-ins](packaging/README.md)
