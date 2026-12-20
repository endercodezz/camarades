# Camarades

**Self-hosted AI gateway for development teams.** One gateway. One team.

Частный шлюз для одной команды. Администратор подключает разрешённые HTTPS API, публикует модели и выдаёт персональные ключи. Клиенты используют свой ключ Camarades. Регистрации, встроенного чата, платежей и автоматической смены аккаунтов нет.

## Запуск

Из каталога проекта на машине с Docker Compose v2 и BuildKit выполните

```sh
docker compose up -d
docker compose ps
docker compose exec gateway cat /run/camarades/ADMIN_TOKEN
```

Последняя команда выводит **секрет администратора**. Сохраните его в менеджере паролей. Откройте [локальную панель](http://127.0.0.1:8080) и вставьте токен. Он остаётся в памяти страницы до выхода или перезагрузки. Переключатель RU/EN доступен до входа и в навигации. Браузер сохраняет только язык и тему.

1. В Providers укажите протокол OpenAI или Anthropic, базовый URL с версией, например `https://api.openai.com/v1`, и разрешённый ключ провайдера.
2. В Models задайте точный ID доступной модели. ID уникален в пределах шлюза. Все активные ключи видят все включённые модели включённых провайдеров.
3. В API Keys выпустите отдельный ключ для каждого участника. Скопируйте его сразу и передайте по защищённому каналу. Для замены отключите старый ключ и создайте новый.
4. В Settings задайте суточный лимит команды. В Usage отображается активность за семь дней, в Logs — последние 100 принятых запросов.

## Конфигурация и данные

Для стандартного запуска файл .env не нужен. Дополнительные параметры описаны в [.env.example](.env.example).

| Параметр Compose | По умолчанию | Назначение |
|---|---|---|
| BIND_ADDR | 127.0.0.1 | Адрес публикации |
| PORT | 8080 | Порт хоста |
| UI_DIR | /ui | Пустое значение отключает раздачу панели |

Для удалённой команды используйте закрытую сеть и HTTPS reverse proxy. Ограничьте доступ к `/admin/` и панели доверенными устройствами. Для SSE отключите буферизацию и настройте тайм-ауты прокси. Выдавайте только персональные ключи, не передавайте команде ADMIN_TOKEN. Провайдер получает содержимое запроса. Проверяйте право команды использовать каждый API.

Сервис init создаёт случайные секреты при первом старте. Том pgdata содержит базу PostgreSQL 17, secrets — ADMIN_TOKEN, MASTER_KEY и пароль прикладной роли, dbkey — пароли для инициализации PostgreSQL. База не публикует порт на хост. Резервируйте базу и секреты согласованно, храните резервные копии зашифрованными. Потеря MASTER_KEY лишает доступа к сохранённым ключам провайдеров. Не удаляйте тома при обновлении. Команда `docker compose down` останавливает сервисы с сохранением томов.

Сервер выполняет встроенные SQL-миграции по номеру под транзакционной блокировкой PostgreSQL до начала обслуживания. Проверка `GET /healthz` возвращает 204 при доступной БД. На SIGTERM даётся 30 секунд на завершение запросов. Compose ждёт 40 секунд. Более долгие стримы могут оборваться.

## Подключение клиентов

Передайте персональный ключ через переменную окружения CAMARADES_API_KEY. Пример для локального клиента после публикации модели `gpt-4.1` в протоколе OpenAI

```sh
curl -fsS http://127.0.0.1:8080/v1/models -H "Authorization: Bearer $CAMARADES_API_KEY"
curl -N http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $CAMARADES_API_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"gpt-4.1","messages":[{"role":"user","content":"Hello"}],"stream":true}'
```

Для OpenCode пример `opencode.jsonc` следует [схеме пользовательского провайдера](https://opencode.ai/docs/providers/). Подставьте действительный ID модели и адрес сервера. Для удалённого клиента замените loopback на HTTPS-адрес команды.

```json
{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "camarades": {
      "name": "Camarades",
      "env": ["CAMARADES_API_KEY"],
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": "http://127.0.0.1:8080/v1" },
      "models": { "gpt-4.1": { "name": "GPT-4.1" } }
    }
  }
}
```

Выберите `camarades/gpt-4.1`. Сверьте формат настроек с версией клиента. Реальный сеанс с OpenCode и внешним провайдером не проверялся.

## API без панели

Для управления передайте `Authorization: Bearer <ADMIN_TOKEN>` и JSON. Идентификаторы ресурсов выдаются сервером.

| Метод и путь | Тело или результат |
|---|---|
| GET /admin/state | Состояние команды, провайдеры, модели, ключи без секретов, статистика, журнал |
| POST /admin/providers | `{"name":"OpenAI","protocol":"openai","base":"https://api.openai.com/v1","secret":"<provider key>"}` |
| POST /admin/models | `{"name":"gpt-4.1","provider":1}` |
| POST /admin/keys | `{"name":"Alex","daily":100}` возвращает id и одноразово key |
| PATCH /admin/keys/1 | `{"daily":150,"enabled":true}` |
| PATCH /admin/team/1 | `{"daily":1000}` |
| PATCH /admin/providers/1 или /admin/models/1 | `{"enabled":false}` |
| DELETE /admin/models/1 или /admin/providers/1 | Сначала удалите связанные модели |

Клиентские маршруты принимают Bearer или X-Api-Key. Поддерживаются GET /v1/models, OpenAI POST /v1/chat/completions, /v1/responses, /v1/embeddings и Anthropic POST /v1/messages, /v1/messages/count_tokens. Запросы передаются в родном протоколе провайдера. Поддержка конкретного маршрута зависит от него. Максимум 8 МиБ JSON, 64 одновременных обработчика и 10 минут на вызов провайдера. Редиректы и автоматические повторы отключены.

Общий лимит при первом запуске равен 1000 запросов в сутки. Один принятый POST расходует одну единицу обеих квот, включая ошибки провайдера и отменённые обращения. GET /v1/models бесплатен для счётчика. Сброс в полночь UTC. Лимиты не контролируют токены или денежные расходы. При исчерпании возвращается HTTP 429.

## Разработка

Go 1.26.6+, PostgreSQL 17, Node 24 для панели. Из корня проекта

```sh
go test ./...
go vet ./...
go build -o camarades ./cmd/app
docker compose -f compose.test.yaml up --abort-on-container-exit --exit-code-from tests
cd frontend
npm ci
npm run check
npm run build
```

Тестовый Compose использует отдельную временную БД и Go race detector. Обычный go test пропускает интеграционный тест. Не задавайте CAMARADES_TEST_PASSWORD для рабочей БД. Опциональный [локальный кеш](build-cache/README.md) помогает при недоступности Go proxy.

Для самостоятельного запуска бинарника создайте БД и роль camarades с правом CREATE в схеме public. Укажите POSTGRES_HOST (по умолчанию 127.0.0.1, порт 5432), POSTGRES_SSL (локально disable), POSTGRES_PASSWORD, ADMIN_TOKEN и MASTER_KEY. Для трёх секретов используйте независимые случайные значения длиной не менее 24 байт. HTTP_ADDR по умолчанию 127.0.0.1:8080. Без UI_DIR сервер работает самостоятельно. Для панели укажите путь к frontend/dist.

См. [архитектуру и ограничения](ARCHITECTURE.md), [правила разработки](AGENTS.md).

## Происхождение

Camarades основан на [AoyoRouter от yawaflua и участников проекта](https://github.com/yawaflua/aoyorouter/tree/3f7fd08e01a1bf7cb43cca6bde0e5dff55bf79f4). Изменения описаны в [NOTICE](NOTICE). Распространяется под [GNU GPL v3](LICENSE).
