# Резервное копирование Flint 2

Скрипт сохраняет штатный архив OpenWrt, снимок активных таблиц маршрутизации, firewall и ipset, версии прошивки и установленных пакетов. Архив создаётся штатной командой `sysupgrade -b -` и передаётся по SSH. На компьютере шифрование выполняет Windows DPAPI с областью текущего пользователя. Архив и сетевой снимок сохраняются одним файлом в `local/backups/`. [Резервирование GL.iNet](https://docs.gl-inet.com/router/en/4/tutorials/how_to_upgrade_downgrade_router/) · [OpenWrt sysupgrade](https://github.com/openwrt/openwrt/blob/openwrt-21.02/package/base-files/files/sbin/sysupgrade) · [Microsoft DPAPI](https://learn.microsoft.com/en-us/dotnet/standard/security/how-to-use-data-protection)

Запуск из PowerShell. При входе OpenSSH использует сохранённый ключ хоста и запрашивает пароль напрямую в консоли.

```powershell
node .\safety\backup.mjs --capture <LAN-IP>
node .\safety\backup.mjs --verify <путь-к-файлу.dpapi>
```

Проверка расшифровывает файл в памяти, проверяет читаемость архива и наличие `network`, `firewall`, `dhcp` и `route_policy`. Отдельный режим `--policy` печатает схему полей и количества, исключая значения правил. Архив DPAPI предназначен для восстановления из той же учётной записи Windows. На работающем Flint 2 проверена читаемость архива, восстановление на устройстве ещё не выполнялось.

При необходимости восстановления сначала сверяются версия и сборка прошивки. Для проблем, вызванных будущим плагином, штатный сценарий — откат его собственных изменений. Полная резервная копия предназначена для отдельного восстановления штатным механизмом GL.iNet с явным согласованием применения.
