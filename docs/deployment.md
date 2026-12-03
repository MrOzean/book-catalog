# Установка и эксплуатация Book Catalog

Руководство предназначено для standalone-релиза и Docker-развёртывания на домашнем сервере. Для разработки из исходников используйте команды из [README](../README.md); Docker для разработки не требуется.

> Проект находится в активной разработке. Перед обновлением всегда создавайте backup: миграции SQLite применяются автоматически только вперёд.

## 1. Данные и системные требования

Внешняя БД, Redis, Node.js и Go на машине пользователя не нужны. Production UI уже встроен в бинарник и Docker-образ.

| Данные                 | Standalone по умолчанию     | Docker                 | Сохранять в backup            |
| ---------------------- | --------------------------- | ---------------------- | ----------------------------- |
| Каталог SQLite         | `data/catalog.sqlite`       | `/data/catalog.sqlite` | Да                            |
| Пользователи и сессии  | `data/users.sqlite`         | `/data/users.sqlite`   | Да                            |
| Поисковый индекс Bleve | `data/search/`              | `/data/search/`        | Нет, перестраивается          |
| Обложки и ресурсы      | `cache/`                    | `/cache/`              | Нет, перестраиваются          |
| Исходные книги         | Путь из настроек библиотеки | `/library`, read-only  | Не входят в backup приложения |

`/data` и `/cache` размещайте на локальном SSD. По SMB/NFS можно подключать исходные книги, но не SQLite и Bleve. Источник библиотеки должен быть доступен приложению только для чтения.

## 2. Первичная настройка и безопасность

До открытия доступа из сети создайте администратора через переменные:

```dotenv
BOOKCATALOG_AUTH_MODE=auto
BOOKCATALOG_ADMIN_USERNAME=admin
BOOKCATALOG_ADMIN_PASSWORD=replace-with-a-long-unique-password
```

Пароль должен содержать минимум 8 символов; используйте длинный уникальный пароль. Bootstrap выполняется только пока в базе нет пользователей. После создания администратора удалите `BOOKCATALOG_ADMIN_PASSWORD` из конфигурации и перезапустите приложение, чтобы секрет не оставался в env и `docker inspect`.

Режим `auto` открывает API только пока нет пользователей; после создания первого пользователя требуется вход. Режим `required` требует вход всегда, поэтому сначала обеспечьте способ создания администратора. Не используйте `open` на публичном интерфейсе.

Восстановить доступ без правки базы можно командой:

```shell
./book-catalog reset-admin -login admin -password "новый-длинный-пароль"
```

Для Docker команда выполняется через `docker compose exec --user abc book-catalog /usr/local/bin/book-catalog reset-admin ...` при запущенном контейнере.

## 3. Docker Compose

### 3.1 Установка

Скопируйте `Dockerfile`, `compose.yaml` и `.env.example` из репозитория либо весь репозиторий. Для использования уже опубликованного образа Dockerfile не нужен, но он может оставаться в каталоге.

```shell
cp .env.example .env
chmod 600 .env
```

Минимальная конфигурация `.env`:

```dotenv
BOOKCATALOG_LIBRARY_PATH=/srv/books
BOOKCATALOG_IMAGE=ghcr.io/owner/book-catalog:v0.1.0
BOOKCATALOG_BIND_ADDRESS=127.0.0.1
BOOKCATALOG_PORT=8080
PUID=1000
PGID=1000
TZ=UTC
BOOKCATALOG_AUTH_MODE=auto
BOOKCATALOG_ADMIN_USERNAME=admin
BOOKCATALOG_ADMIN_PASSWORD=replace-with-a-long-unique-password
```

- Замените `owner`, версию и путь библиотеки на свои. Для локальной чистой сборки используйте `BOOKCATALOG_IMAGE=book-catalog:local`.
- `PUID`/`PGID` должны соответствовать пользователю, который может читать исходные книги и должен владеть файлами данных. На Linux их показывает команда `id`.
- `/data` и `/cache` хранятся в именованных томах `book-catalog-data` и `book-catalog-cache`.
- `/library` монтируется read-only и не переназначается init-скриптами.
- Не задавайте Compose-поле `user`: оно обходит схему LinuxServer.io `PUID`/`PGID`.

Запуск опубликованного образа:

```shell
docker compose pull
docker compose up -d
docker compose ps
docker compose logs -f book-catalog
```

Если GHCR package приватный, сначала выполните `docker login ghcr.io` с учётными данными, имеющими право чтения пакета.

Локальная чистая сборка без установленных Go/Node.js:

```shell
docker compose up -d --build
```

Откройте `http://127.0.0.1:8080/` на сервере. Для LAN без reverse proxy задайте `BOOKCATALOG_BIND_ADDRESS=0.0.0.0`, но не публикуйте открытый порт в интернет. Внутри приложения путь к источнику должен быть контейнерным: например, `/library/flibusta` и `/library/flibusta/flibusta.inpx`, а не `/srv/books/flibusta`.

Образ содержит healthcheck, запускающий `/usr/local/bin/book-catalog healthcheck`. Статус `healthy` виден в `docker compose ps`. `restart: unless-stopped` не перезапускает контейнер только из-за `unhealthy`; разберите причину через логи.

### 3.2 Обновление Docker

Для контролируемых обновлений фиксируйте версию в `BOOKCATALOG_IMAGE`, а не полагайтесь только на `latest`.

1. Создайте backup по разделу [7.1](#71-создание-backup).
2. Запишите текущую версию образа для возможного отката.
3. Укажите новую версию в `.env`.
4. Выполните:

```shell
docker compose pull
docker compose up -d
docker compose logs -f book-catalog
```

5. Дождитесь `healthy` и проверьте UI, поиск и чтение тестовой книги.

При локальной сборке из исходников вместо `pull` обновите checkout и выполните `docker compose up -d --build`. Миграции SQLite применятся при старте автоматически. Требование полного reindex, если оно появится, указывается в release notes отдельно.

## 4. Standalone Windows/Linux/macOS

### 4.1 Установка и проверка пакета

Скачайте из GitHub Release архив для своей платформы и соответствующий `.sha256`:

- Windows AMD64/ARM64 — ZIP;
- Linux AMD64/ARM64 — `tar.gz`;
- macOS AMD64/ARM64 — `tar.gz`.

Проверка на Linux/macOS из каталога с файлами:

```shell
sha256sum -c book-catalog_v0.1.0_linux_amd64.tar.gz.sha256
```

На Windows сравните `Get-FileHash -Algorithm SHA256 <archive>` с содержимым checksum-файла. Бинарники пока не подписываются и не нотаризируются; скачивайте их только из своего GitHub Releases.

Распакуйте архив. Запуск без аргументов стартует сервер; Node.js, Go и рядом лежащая папка `static` не нужны.

Linux/macOS пример:

```shell
export BOOKCATALOG_DATA_DIR=/var/lib/book-catalog/data
export BOOKCATALOG_CACHE_DIR=/var/cache/book-catalog
export BOOKCATALOG_HTTP_HOST=127.0.0.1
export BOOKCATALOG_HTTP_PORT=8080
./book-catalog
```

Windows PowerShell пример для текущего пользователя:

```powershell
$env:BOOKCATALOG_DATA_DIR = "$env:LOCALAPPDATA\BookCatalog\data"
$env:BOOKCATALOG_CACHE_DIR = "$env:LOCALAPPDATA\BookCatalog\cache"
$env:BOOKCATALOG_ADMIN_USERNAME = 'admin'
$env:BOOKCATALOG_ADMIN_PASSWORD = 'replace-with-a-long-unique-password'
.\book-catalog.exe
```

Для автозапуска на Windows настройте планировщик заданий или выбранный service wrapper с теми же переменными окружения; на macOS — `launchd`. Сам бинарник не требует дополнительных аргументов `serve`.

Проверка из другого терминала:

```shell
./book-catalog healthcheck
./book-catalog healthcheck -url http://127.0.0.1:8080/readyz -timeout 3s
```

`/healthz` проверяет процесс, `/readyz` дополнительно выполняет ping обеих SQLite-баз.

### 4.2 Пример systemd для Linux

Создайте пользователя и каталоги:

```shell
sudo useradd --system --user-group --home /var/lib/book-catalog --shell /usr/sbin/nologin bookcatalog
sudo install -d -o bookcatalog -g bookcatalog /opt/book-catalog /var/lib/book-catalog/data /var/cache/book-catalog
sudo install -o bookcatalog -g bookcatalog -m 0755 ./book-catalog /opt/book-catalog/book-catalog
```

`/etc/default/book-catalog` с правами `root:root 0600`:

```dotenv
BOOKCATALOG_AUTH_MODE=auto
BOOKCATALOG_ADMIN_USERNAME=admin
BOOKCATALOG_ADMIN_PASSWORD=replace-with-a-long-unique-password
```

`/etc/systemd/system/book-catalog.service`:

```ini
[Unit]
Description=Book Catalog
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=bookcatalog
Group=bookcatalog
WorkingDirectory=/opt/book-catalog
Environment=BOOKCATALOG_HTTP_HOST=127.0.0.1
Environment=BOOKCATALOG_HTTP_PORT=8080
Environment=BOOKCATALOG_DATA_DIR=/var/lib/book-catalog/data
Environment=BOOKCATALOG_CACHE_DIR=/var/cache/book-catalog
EnvironmentFile=-/etc/default/book-catalog
ExecStart=/opt/book-catalog/book-catalog
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

Запуск:

```shell
sudo systemctl daemon-reload
sudo systemctl enable --now book-catalog
sudo systemctl status book-catalog
sudo -u bookcatalog /opt/book-catalog/book-catalog healthcheck
```

Пользователь `bookcatalog` должен иметь read-only доступ к книгам. После создания администратора удалите его пароль из `/etc/default/book-catalog` и выполните `systemctl restart`.

### 4.3 Обновление standalone

1. Создайте backup.
2. Остановите сервер (`systemctl stop book-catalog`, службу Windows или `launchctl`).
3. Сохраните прежний бинарник как `book-catalog.previous`.
4. Проверьте checksum и установите новый бинарник на прежнее место.
5. Запустите сервер, проверьте логи, healthcheck и основные операции.

Не обновляйте бинарник через непроверенный файл и не удаляйте прежнюю версию до завершения проверки.

## 5. Откат версии

**Откат — это восстановление совместимой пары «бинарник + данные», а не только замена бинарника.** Если новая версия применила миграции, старый бинарник может не понять новую схему. SQL down-миграций сейчас нет.

1. Остановите приложение.
2. Верните прежний Docker image или standalone-бинарник.
3. Восстановите `catalog.sqlite` и `users.sqlite` из backup, созданного **до обновления**.
4. Запустите приложение и проверьте healthcheck.
5. Выполните полный reindex: Bleve не входит в backup и мог остаться от другой версии.

Если уверены, что миграций не было, замены бинарника может быть достаточно, но восстановление заранее созданного backup остаётся безопасным сценарием. Не восстанавливайте данные на работающем сервере.

## 6. Reverse proxy и HTTPS

### 6.1 Общие правила

- Backend слушает HTTP на `127.0.0.1:8080`; HTTPS терминируется на reverse proxy.
- Не пробрасывайте порт `8080` напрямую в интернет.
- Используйте отдельное доменное имя, например `books.example.com`.
- Установка в подпуть `/books/` сейчас не поддерживается: Angular и API используют абсолютные пути `/`, `/api`, `/swagger`.
- OIDC требует явного внешнего callback: `BOOKCATALOG_OIDC_REDIRECT_URI=https://books.example.com/api/v1/auth/oidc/callback`. `BOOKCATALOG_OIDC_UI_BASE_URL=/` можно оставить. `BOOKCATALOG_OIDC_ISSUER` — issuer провайдера (у Authentik это поле Issuer провайдера, вида `https://sso.example.com/application/o/book-catalog/`), **без** хвоста `/.well-known/openid-configuration`; подробности и таблица терминологии — в [reference.md](reference.md#oidc-вход).
- `/healthz` и `/readyz` открыты для проб. Swagger UI и OpenAPI document также не защищены сессией; при необходимости ограничьте `/swagger/` на proxy.
- Session cookie имеет `HttpOnly` и `SameSite=Lax`, но текущая версия ещё не выставляет `Secure` автоматически по `X-Forwarded-Proto`. Не предоставляйте приложение по публичному HTTP и оставляйте backend на loopback: redirect на HTTPS не защищает уже выпущенную cookie при первом HTTP-запросе. После проверки домена включите HSTS. Улучшение доверенной proxy-конфигурации запланировано в M9.

### 6.2 Caddy

Caddy автоматически получает и обновляет сертификат при доступных портах 80/443 и корректной DNS-записи:

```caddyfile
books.example.com {
	reverse_proxy 127.0.0.1:8080
}
```

Caddy сам передаёт `Host` и стандартные `X-Forwarded-*` заголовки. После запуска проверьте `https://books.example.com/healthz`, UI и вход. HSTS включайте только после подтверждения стабильной работы HTTPS.

### 6.3 Nginx

```nginx
server {
	listen 80;
	server_name books.example.com;
	return 301 https://$host$request_uri;
}

server {
	listen 443 ssl;
	server_name books.example.com;

	ssl_certificate /etc/letsencrypt/live/books.example.com/fullchain.pem;
	ssl_certificate_key /etc/letsencrypt/live/books.example.com/privkey.pem;

	location / {
		proxy_pass http://127.0.0.1:8080;
		proxy_http_version 1.1;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
		proxy_read_timeout 300s;
		proxy_send_timeout 300s;
		proxy_buffering off;
	}
}
```

`proxy_buffering off` и увеличенные timeout полезны для больших скачиваемых книг и потокового извлечения архивов. Сертификат можно выпустить через Certbot или существующую инфраструктуру ACME. Проверяйте конфигурацию через `nginx -t` перед reload.

## 7. Резервное копирование

### 7.1 Создание backup

Backup использует `VACUUM INTO` и создаёт согласованные снапшоты SQLite на работающем сервере. Целевой каталог должен быть новым или пустым: существующие `catalog.sqlite` и `users.sqlite` не перезаписываются. Не копируйте живые SQLite/WAL-файлы обычным `cp` вместо этой команды.

Docker:

```shell
backup_dir="/data/backups/manual-$(date -u +%Y%m%dT%H%M%SZ)"
docker compose exec --user abc book-catalog /usr/local/bin/book-catalog backup -out "${backup_dir}"
printf 'Backup: %s\n' "${backup_dir}"
```

Для дополнительной копии на хосте:

```shell
mkdir -p ./backups
docker compose cp "book-catalog:${backup_dir}" "./backups/"
```

Standalone с конфигурацией из раздела systemd:

```shell
backup_dir="/var/lib/book-catalog/data/backups/manual-$(date -u +%Y%m%dT%H%M%SZ)"
sudo -u bookcatalog env BOOKCATALOG_DATA_DIR=/var/lib/book-catalog/data \
  /opt/book-catalog/book-catalog backup -out "${backup_dir}"
```

Результат: `catalog.sqlite`, `users.sqlite`, `backup.json`. В backup не входят книги, Bleve и `/cache`. Большой каталог копируется полностью, поэтому заранее обеспечьте место и время. Храните несколько независимых копий, минимум одну — вне сервера и вне Docker volume. Периодически проверяйте restore на отдельном каталоге данных.

### 7.2 Восстановление Docker

Остановите сервер перед restore. Пример использует backup, оставшийся в `/data/backups/pre-v0.2.0` внутри named volume:

```shell
docker compose stop
docker compose run --rm --no-deps \
  --entrypoint /usr/local/bin/book-catalog \
  book-catalog restore -from /data/backups/pre-v0.2.0
docker compose up -d
```

`--entrypoint` намеренно обходит `/init`, пока основной сервер остановлен. Restore запускается от root и сохраняет прежние базы с суффиксом `.bak-<timestamp>`; при следующем обычном старте init снова назначит `/data` выбранным `PUID`/`PGID`.

Если restore выполняется для отката, сначала верните прежний `BOOKCATALOG_IMAGE`, затем выполните эти команды. После запуска проверьте пользователей и каталог и запустите полный reindex от администратора:

```http
POST /api/v1/search/reindex
Authorization: Bearer <admin-token>
Content-Type: application/json

{}
```

Endpoint возвращает фоновую задачу `202 Accepted`; дождитесь её завершения через `GET /api/v1/jobs`. Восстановленные пользовательские сессии соответствуют моменту backup, поэтому пользователям может потребоваться повторный вход.

### 7.3 Восстановление standalone

```shell
sudo systemctl stop book-catalog
sudo -u bookcatalog env BOOKCATALOG_DATA_DIR=/var/lib/book-catalog/data \
  /opt/book-catalog/book-catalog restore \
  -from /var/lib/book-catalog/data/backups/pre-v0.2.0
sudo systemctl start book-catalog
sudo -u bookcatalog /opt/book-catalog/book-catalog healthcheck
```

Прежние SQLite/WAL/SHM-файлы сохраняются с суффиксом `.bak-<timestamp>`. Не удаляйте их до проверки восстановления. После restore выполните полный reindex, как описано выше.

## 8. Проверка после установки, обновления или restore

1. `book-catalog healthcheck` и `/readyz` завершаются успешно.
2. UI открывается по корневому пути и по прямой ссылке client-side маршрута.
3. Вход работает, права reader/admin различаются.
4. Библиотека доступна read-only, файлы скачиваются.
5. Поиск возвращает результаты; после restore дождитесь полного reindex.
6. Backup находится не только в том же Docker volume или на том же диске.
7. В `.env`, `/etc/default/book-catalog` и логах не остаётся bootstrap-пароль администратора.
