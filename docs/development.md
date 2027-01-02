# Сборка и тестирование

[← Camarades](../README.md)

## Разработка

Go 1.26.12+, PostgreSQL 19, Node 24+ для панели. Образ и CI собираются версиями из [Dockerfile](../Dockerfile). Из корня проекта

```sh
go test ./...
go vet ./...
go build -o .tmp/camarades ./cmd/app
docker compose -f compose.test.yaml up --abort-on-container-exit --exit-code-from tests
cd frontend
npm ci
npm run check
npm run build
```

Тестовый Compose использует отдельную временную БД и Go race detector. Обычный go test пропускает интеграционный тест. Не задавайте CAMARADES_TEST_PASSWORD для рабочей БД.

[Проверка провайдеров](provider-tests.md) описывает тестовый HTTPS-сервер, матрицу маршрутов и добавление сценариев без внешних ключей.

Если `proxy.golang.org` недоступен, Go-модули можно взять из локального кеша `.tmp/build-cache`. Его читают `Dockerfile` (как `GOPROXY=file://…` перед `proxy.golang.org`) и `compose.test.yaml` (монтирует в `/cache`). Заполните его файлами `.info`, `.mod` и `.zip` модулей из `go.mod`, сохранив относительные пути, из кеша Go на хосте:

```sh
mkdir -p .tmp/build-cache
cp -r "$(go env GOMODCACHE)/cache/download/." .tmp/build-cache/
```

Go сверяет модули с `go.sum`, поэтому подменить их через кеш нельзя. Если модуля нет в кеше, сборка идёт в `proxy.golang.org`. Не кладите туда учётные данные: каталог попадает в контекст сборки Docker.

Для самостоятельного запуска бинарника создайте БД и роль camarades с правом CREATE в схеме public. Укажите POSTGRES_HOST (по умолчанию 127.0.0.1, порт 5432), POSTGRES_SSL (локально disable), POSTGRES_PASSWORD и MASTER_KEY. Для этих секретов используйте независимые случайные значения длиной не менее 24 байт. HTTP_ADDR по умолчанию 127.0.0.1:8080. Без UI_DIR сервер работает самостоятельно. Для панели укажите путь к frontend/dist.

См. [архитектуру и ограничения](../ARCHITECTURE.md), [правила разработки](../AGENTS.md).

## Проверки GitHub Actions

Для каждого PR в main и каждого обновления main запускаются пять заданий. Go проверяется с PostgreSQL и детектором гонок, панель проходит проверку типов и сборку, Docker Compose запускается с нуля с проверкой healthcheck, закрытого доступа к администрированию и восстановления из резервной копии, а установщик ставит шлюз с Caddy по HTTPS из собранного образа и проверяет обновление без потери данных. Пятое задание ставит последний опубликованный релиз, заполняет его командой, участником, ключом и моделью, обновляет до текущей сборки, откатывает и обновляет снова, проверяя данные на каждом шаге ([ops/upgrade_test.sh](../ops/upgrade_test.sh)). Версии Go и Node для CI берутся из Dockerfile ([ops/versions.sh](../ops/versions.sh)), поэтому проверяется то, что попадает в образ. [Конфигурация CI](../.github/workflows/ci.yml).
