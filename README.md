# Camarades

Частный шлюз к языковым моделям для небольших команд. Администратор подключает провайдеров и выбирает модели для каждой команды. Участник получает один ключ Camarades для клиентов OpenAI и Anthropic.

В разделе «Google · Gemini» можно [подключить подписку Antigravity](docs/providers.md#подписка-google-antigravity), вставить ключ Gemini из AI Studio или [войти через Google для Vertex AI](docs/providers.md#gemini-через-google-oauth). Всё настраивается в панели.

## Быстрый старт

**На сервере.** Направьте домен на Linux-сервер, откройте порты 80 и 443 и замените `gw.example.com` своим доменом.

```sh
curl -fsSL https://github.com/endercodezz/camarades/releases/latest/download/install.sh | sudo sh -s -- gw.example.com
```

Установщик запустит шлюз, PostgreSQL и Caddy с HTTPS. Откройте `https://gw.example.com`.

**Локально.** Из корня репозитория с Docker Compose v2 и BuildKit выполните

```sh
docker compose up -d --wait
docker compose exec gateway camarades init-admin admin
```

Откройте [локальную панель](http://127.0.0.1:8080).

В обоих случаях логин — `admin`. Сохраните случайный пароль из терминала, он выводится один раз. Войдите в панель и настройте двухфакторную аутентификацию.

## Первый запрос

1. В разделе «Команда» создайте участника.
2. В «Провайдерах и моделях» подключите провайдера и опубликуйте модель для той же команды. Перед подключением ознакомьтесь с риском блокировки аккаунта и возможными расходами.
3. В «Команде» нажмите «Выдать ключ» у участника. Скопируйте ключ сразу и передайте его участнику по защищённому каналу.
4. В «Тестовом чате» вставьте ключ, выберите модель и отправьте сообщение. Каждый запрос расходует суточные лимиты команды, модели и ключа.

Если модель не появилась, проверьте настройки командой `docker compose exec gateway camarades doctor` из каталога установки. Она проверяет права и квоты без обращения к провайдеру.

## Подключение клиентов

| Клиент | Как подключить |
| --- | --- |
| [OpenCode](docs/clients.md#opencode) | В личном кабинете нажмите «Подключить OpenCode» и выполните команду для своей ОС. |
| [OpenAI SDK и curl](docs/clients.md#подключение-клиентов) | Укажите `https://gw.example.com/v1` и персональный ключ Camarades. |
| [Claude Code](docs/clients.md#claude-code-и-другие-клиенты-anthropic) | Задайте `ANTHROPIC_BASE_URL=https://gw.example.com` и передайте ключ в `ANTHROPIC_AUTH_TOKEN`. |

## Документация

- [Установка, обновление, откат и резервные копии](docs/server.md)
- [Участники, доступ и лимиты](docs/team.md)
- [Провайдеры, подписки и резервные ключи](docs/providers.md)
- [Клиенты и API](docs/clients.md)
- [Сборка и тесты](docs/development.md) · [Архитектура](ARCHITECTURE.md) · [История версий](CHANGELOG.md)

## Авторы и лицензия

© 2026–2027 [endercodezz](https://github.com/endercodezz) и [участники Camarades](https://github.com/endercodezz/camarades/graphs/contributors).

Camarades основан на [AoyoRouter](https://github.com/yawaflua/aoyorouter/tree/3f7fd08e01a1bf7cb43cca6bde0e5dff55bf79f4) от yawaflua и участников проекта. Лицензия Camarades — [GNU GPL v3](LICENSE). Сведения о стороннем коде и данных приведены в [NOTICE](NOTICE), [LICENSE.codex](LICENSE.codex) и [NOTICE.codex](NOTICE.codex).
