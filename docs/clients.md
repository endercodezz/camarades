# Клиенты и API

[← Camarades](../README.md)

## Тестовый чат

Откройте «Тестовый чат» в панели администратора или внизу личного кабинета. Вставьте ключ Camarades, загрузите список моделей и отправьте сообщение. Ключ, выпущенный в текущем сеансе панели, подставится сам. Чат обращается к `/v1` как обычный клиент, поэтому запросы расходуют квоты и попадают в журнал без текста. Ключ и переписка хранятся только в памяти страницы. Файлы, инструменты и Markdown не поддерживаются. Модели для embeddings в чате не работают.

## Подключение клиентов

Передайте персональный ключ через переменную окружения CAMARADES_API_KEY. Пример для локального клиента после публикации модели `gpt-4.1` в протоколе OpenAI

```sh
curl -fsS http://127.0.0.1:8080/v1/models -H "Authorization: Bearer $CAMARADES_API_KEY"
curl -N http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $CAMARADES_API_KEY" -H 'Content-Type: application/json' \
  -d '{"model":"gpt-4.1","messages":[{"role":"user","content":"Hello"}],"stream":true}'
```

Любой клиент с поддержкой OpenAI Chat Completions подключается так же: адрес `https://ваш-домен/v1` и ключ Camarades.

### OpenCode

1. Откройте «Подключение клиента» в личном кабинете или окно только что выпущенного ключа и нажмите «Подключить OpenCode».
2. Выберите Windows или Linux/macOS, скопируйте команду и выполните её в терминале.
3. Запустите `opencode` и выберите модель через `/models`. В списке будут все модели, доступные ключу.

Команда выглядит так. Вместо ключа в ней одноразовый код, который действует 15 минут, поэтому ключ не попадает в историю команд, адреса и журналы:

```powershell
& ([scriptblock]::Create((irm https://gw.example.com/connect/opencode.ps1))) https://gw.example.com КОД
```

```sh
curl -fsSL https://gw.example.com/connect/opencode.sh | sh -s -- https://gw.example.com КОД
```

Скрипт добавляет провайдера `camarades` в глобальную конфигурацию OpenCode и не трогает остальные настройки и комментарии. Перед изменением он сохраняет копию рядом: `opencode.json.camarades-backup-ДАТА`. Чтобы вернуть прежнее состояние, замените файл этой копией. Ключ лежит отдельно в `~/.config/camarades/opencode.key` с доступом только для вашей учётной записи. Если конфигурацию не удаётся разобрать, скрипт ничего не меняет.

OpenCode 2 сам обновляет список моделей: он спрашивает шлюз при запуске и каждые 10 минут. В OpenCode 1 список обновляет новая команда из панели. Она же нужна, чтобы сменить ключ, и один раз тем, кто подключил OpenCode до появления автообновления.

Шлюз сообщает OpenCode размер контекста, поддержку картинок, инструментов и уровни рассуждений. Эти сведения взяты из снимка каталога [models.dev](https://models.dev) и поставляются вместе со шлюзом, лишних запросов он не делает. Для неизвестной модели OpenCode использует свои значения.

Отключение удаляет только провайдера `camarades` и файл ключа:

```powershell
& ([scriptblock]::Create((irm https://gw.example.com/connect/opencode.ps1))) remove
```

```sh
curl -fsSL https://gw.example.com/connect/opencode.sh | sh -s -- remove
```

Для ручной настройки сохраните ключ в `~/.config/camarades/opencode.key` и добавьте блок в `~/.config/opencode/opencode.json`. Готовый блок со всеми моделями показывает панель в «Настроить вручную»:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "camarades": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "Camarades",
      "options": {
        "baseURL": "https://gw.example.com/v1",
        "apiKey": "{file:~/.config/camarades/opencode.key}"
      },
      "models": { "gpt-4.1": { "name": "gpt-4.1" } }
    }
  },
  "providers": {
    "camarades": {
      "package": "@opencode/ai/providers/openai-compatible",
      "name": "Camarades",
      "settings": {
        "baseURL": "https://gw.example.com/v1",
        "apiKey": "{file:~/.config/camarades/opencode.key}"
      },
      "discovery": { "format": "openrouter" }
    }
  }
}
```

Раздел `provider` читает OpenCode 1, `providers` — OpenCode 2.

Подключение проверено с OpenCode 1.19.6 и 2.6.6 в Windows (PowerShell 5.1 и Git Bash): один ключ, модели трёх семейств, потоковые ответы, вызовы инструментов, картинки, уровни рассуждений и появление новой модели без повторной команды в OpenCode 2. Провайдеры при этом имитировались. Настоящие подписки и macOS не проверялись.

### Модели Anthropic

Для моделей Anthropic шлюз переводит /v1/chat/completions в Messages API и обратно. Поддерживаются текст, встроенные изображения, системные сообщения, вызовы инструментов с аргументами по частям, результаты инструментов, tool_choice, parallel_tool_calls, max_tokens, temperature (не выше 1), top_p и stop. Если клиент не задал max_tokens, шлюз ставит 8192. Системные сообщения из середины диалога переносятся в общий system. reasoning_effort передаётся как output_config.effort, если модель знает такой уровень. response_format не поддерживается и возвращает 400. Рассуждения модели приходят в reasoning_content, если провайдер их прислал. Для /v1/messages действуют [ограничения API](server.md#ограничения-api). Если в запросе есть инструменты, шлюз отмечает системную инструкцию и последнее сообщение для кеша подсказок Anthropic: агент повторяет длинный диалог на каждом шаге, и повторная часть обходится дешевле.

Когда диалог не помещается в окно модели, шлюз возвращает 400 с кодом `context_length_exceeded` для любых провайдеров, и OpenCode сжимает диалог сам.

### Claude Code и другие клиенты Anthropic

Тот же ключ и адрес шлюза подходят клиентам Messages API. Любая опубликованная модель чата отвечает на `/v1/messages`. Пример для Claude Code в Linux и macOS:

```sh
export ANTHROPIC_BASE_URL=https://ВАШ-ДОМЕН
export ANTHROPIC_AUTH_TOKEN=sk-cm-...
export ANTHROPIC_MODEL=muse
export ANTHROPIC_DEFAULT_HAIKU_MODEL=muse
export CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1
claude
```

`muse` — имя модели в шлюзе. Адрес указывается без `/v1`. Последняя переменная отключает возможности, которым нужен заголовок Anthropic-Beta: шлюз его не передаёт.

Anthropic, OpenCode и Muse получают запрос в родном формате. Для ключей OpenAI-совместимых API, Mistral, DeepSeek и Gemini, а также аккаунтов ChatGPT и Gemini шлюз переводит его в Chat Completions и обратно: текст, встроенные изображения, вызовы инструментов и их результаты, tool_choice, stop_sequences, рассуждения и расход токенов. Особенности перевода:

- `metadata` и `context_management` принимаются, но провайдеру не передаются. Системные сообщения из середины диалога переносятся в общий system.
- `max_tokens` больше предела модели уменьшается до него, если модель есть в каталоге шлюза.
- `top_k`, `cache_control` и настройки `thinking` при переводе отбрасываются. `output_config.effort` передаётся только ChatGPT.
- Рассуждения возвращаются блоками `thinking` с пометкой шлюза. DeepSeek получает их обратно вместе с историей, Gemini — свою подпись вызова инструмента. Другим провайдерам эти блоки не отправляются.
- Модель можно сменить посреди диалога с вызовами инструментов. Шлюз убирает поля прежнего провайдера, а для Gemini 3 и DeepSeek добавляет значения, без которых они отклоняют чужую историю. С настоящими ключами это не проверялось.
- `/v1/messages/count_tokens` работает только у Anthropic и Muse, остальные отвечают 404.

## API без панели

Вход по паролю выполняется через `POST /auth/login` с JSON `{"name":"alex","password":"<password>"}`. При включённой 2FA добавьте поле `code`. Полученный token действует 12 часов. Передавайте его как Bearer в `GET /me` для просмотра личных лимитов или `POST /auth/logout` для завершения сессии. Сессия администратора также открывает /admin. Для входа действует ограничение в 10 попыток в минуту с одного IPv4 или IPv6 /64 на процесс. Неверный пароль при входе не блокирует аккаунт. Пять ошибок второго фактора при верном пароле или проверок в настройках блокируют вход на пять минут. Сбросить пароль может администратор через PATCH /admin/accounts/1. Отключение аккаунта закрывает сессии и приостанавливает его API-ключи.

Для управления войдите через `POST /auth/login` как администратор с 2FA и передайте полученный token в `Authorization: Bearer <token>` вместе с JSON. Статического токена администратора нет. Идентификаторы ресурсов выдаются сервером.

| Метод и путь | Тело или результат |
|---|---|
| GET /admin/state | Состояние команды, провайдеры, модели, ключи без секретов, статистика, журнал |
| POST /admin/teams | `{"name":"Backend","daily":400}` или `{"name":"Backend","unlimited":true}` |
| POST /admin/accounts | `{"name":"alex","team":1,"role":"user"}` возвращает `id` и однократно `password` |
| PATCH /admin/accounts/1 | Одно изменение за запрос: `{"enabled":false}`, `{"password":"<new random password>"}`, `{"reset":true}` (возвращает новый случайный `password`), `{"role":"admin"}` или `{"team":2}`. При переводе в другую команду ключи аккаунта переходят вместе с ним, сеансы сохраняются. Остальные изменения завершают сеансы аккаунта |
| POST /admin/accounts/1/unlock | Снять временную блокировку входа |
| DELETE /admin/accounts/1/sessions | Завершить все сеансы аккаунта |
| POST /auth/logout-others | Завершить остальные сеансы своего аккаунта. Нужен Bearer текущей сессии |
| POST /admin/providers | `{"name":"OpenAI","protocol":"openai","base":"https://api.openai.com/v1","secret":"<provider key>","consent":true}` |
| POST /admin/antigravity/login, /me/antigravity/login | `{"consent":true}` возвращает ссылку `url` и `ticket` для завершения входа |
| POST /admin/antigravity/import, /me/antigravity/import | `{"name":"Work","consent":true,"ticket":"…","callback":"<адрес возврата>"}` или `{"name":"Work","consent":true,"auth":{"refresh_token":"…"}}`. Дальше аккаунтом управляют маршруты `/gemini/{id}` |
| POST /admin/gemini/client | Сохранить общий OAuth-клиент: `{"client":{"clientID":"…","clientSecret":"…","redirectURI":"https://ваш-домен/auth/gemini/callback"},"consent":true}` |
| POST /admin/gemini/login, /me/gemini/login | `{"name":"Work","project":"my-project","consent":true}` возвращает ссылку для входа в том же браузере. Необязательное поле `client` задаёт свой OAuth-клиент для этого аккаунта |
| POST /admin/gemini/{id}/approve, /admin/gemini/{id}/reject | Одобрить или отклонить предложение |
| PATCH или DELETE /admin/gemini/{id}, DELETE /me/gemini/{id} | Включить или отключить через `{"enabled":false}`, удалить аккаунт или отозвать своё предложение |
| PATCH /admin/providers/1 | `{"secret":"<new key>","consent":true}` заменяет ключ, снимает паузу и отметку об отказе. `{"enabled":true}` тоже снимает паузу |
| PATCH /me/providers/1 | `{"secret":"<new key>","consent":true}` заменяет ключ в своём предложении |
| POST /admin/models | `{"name":"gpt-4.1","provider":1,"team":1,"daily":200}` или `"unlimited":true` вместо `daily` |
| POST /admin/providers/1/models | Модели провайдера: `[{"id":"gpt-4.1","chat":true}]`. `chat` отличает модели чата от остальных |
| POST /admin/providers/1/publish | `{"team":1,"models":["gpt-4.1","gpt-5.5"],"daily":200}` или `"unlimited":true`. До 400 моделей и 16 КБ за запрос. Возвращает `added`, занятые имена пропускаются |
| POST /admin/keys | `{"name":"Alex","account":1,"team":1,"useDefault":true}` берёт лимит новых ключей команды. Вместо `useDefault` можно задать `"daily":100` или `"unlimited":true`. Возвращает id и одноразово key |
| PATCH /admin/keys/1 | `{"daily":150,"enabled":true}` или `{"unlimited":true}`. `{"models":[1,2]}` оставляет ключу только эти модели, `{"allModels":true}` снова открывает все |
| PATCH /admin/team/1 | `{"name":"Design","daily":1000,"defaultKeyLimit":{"daily":100}}`. Поля можно менять отдельно. Вместо `"daily":1000` или вложенного `"daily":100` допустимо `"unlimited":true` |
| PATCH /admin/models/1 или /admin/keys/1 | `{"team":1,"daily":200}` меняет лимит, если объект принадлежит указанной команде |
| PATCH /admin/team/1, /admin/models/1 или /admin/keys/1 | `{"tokenLimit":{"daily":1000000}}` задаёт суточный лимит токенов, `{"tokenLimit":{"unlimited":true}}` снимает. Поле `tokenLimit` принимают и POST /admin/teams, /admin/models, /admin/keys |
| POST /admin/team/1/reset | `{"scope":"team","confirm":true}`, `{"scope":"model","id":2,"confirm":true}` или `{"scope":"key","id":3,"confirm":true}` сбрасывает один счётчик выбранной команды |
| PATCH /admin/providers/1 или /admin/models/1 | `{"enabled":false}` |
| PATCH /admin/models/1 | `{"fallbacks":[{"provider":2},{"provider":3,"upstream":"gpt-4.1-mini"}]}` заменяет цепочку резервных ключей целиком, `[]` её очищает. Только для моделей протоколов `openai` и `anthropic`, до восьми ключей. Текущая цепочка видна в поле `fallbacks` модели в `GET /admin/state`. `{"balance":true}` распределяет персональные ключи по этой цепочке |
| POST /connect/codes | С ключом Camarades: `{"client":"opencode","origin":"https://gw.example.com"}` возвращает одноразовый код на 15 минут и готовую конфигурацию |
| DELETE /admin/models/1 или /admin/providers/1 | Сначала удалите связанные модели |

При подключении нового ключа или аккаунта сервер требует `"consent":true` и у администратора, и у участника. Это касается также проверки нового ключа через `/admin/providers/check` или `/me/providers/check`, входа ChatGPT и импорта auth.json. Уже подключённые ресурсы продолжают работать.

Клиентские маршруты принимают Bearer или X-Api-Key. Поддерживаются GET /v1/models, OpenAI POST /v1/chat/completions, /v1/responses, /v1/embeddings и Anthropic POST /v1/messages, /v1/messages/count_tokens. Чат доступен через /v1/chat/completions и /v1/messages для любой модели чата: если провайдер не знает формат клиента, шлюз переводит запрос и ответ. Остальные маршруты передаются в родном протоколе, их поддержка зависит от провайдера. Максимум 8 МиБ JSON, 64 одновременных обработчика и 10 минут на вызов провайдера. Редиректы и автоматические повторы отключены, кроме обновления токенов, переключения между аккаунтами ChatGPT, Gemini или OpenCode и перехода на [резервные ключи модели](providers.md#резервные-ключи-модели).

Командный лимит при первом запуске равен 1000 запросов в сутки. Один принятый POST расходует одну единицу каждой из трёх квот, включая ошибки провайдера и отменённые обращения. GET /v1/models бесплатен для счётчика. Сброс в полночь UTC. Токены ограничивает [отдельный лимит](team.md#лимиты-токенов), денежные расходы шлюз не контролирует. При исчерпании локальной квоты шлюз возвращает HTTP 429 и заголовок `Retry-After` с числом секунд до полуночи UTC. Если лимит сработал у внешнего API, шлюз передаёт его `Retry-After`, когда этот заголовок есть.

Команду, модель и отдельный ключ можно сделать безлимитными: в панели флажок «Без лимита», в API `"unlimited":true`. Новое значение `daily` снова включает лимит. Запросы безлимитного уровня по-прежнему считаются в статистике, а остальные квоты продолжают действовать: безлимитный ключ в команде с лимитом упирается в лимит команды. В `GET /me` и `GET /admin/state` у безлимитного уровня `daily` и `remaining` равны `null`.

В ответе `GET /me` поле `remaining` показывает остаток запросов отдельно у команды, каждого своего ключа и каждой доступной модели. Для выбранной пары ключа и модели доступно не больше минимума из трёх остатков. Другие участники могут израсходовать общую квоту. Для токенов рядом стоят `tokens` (расход за сегодня), `tokenDaily` и `tokensRemaining`, без лимита последние два равны `null`.

При обращении к обычному HTTPS API начало ответа ожидается до пяти минут. Тайм-аут даёт HTTP 504, другая сетевая ошибка — 502. Если передача уже началась, причину обрыва можно увидеть в журнале. Код 499 в журнале означает отмену клиентом или ошибку записи клиенту. Колонка «Причина» в журнале показывает, что пошло не так и что сделать: исчерпанный лимит, недоступная модель, код ошибки провайдера, переключение аккаунтов ChatGPT. Флажок «Только ошибки» оставляет неудачные запросы. Отклонённые до списания запросы помечены «Квота не списана». Тексты запросов и ответов, ключи и сообщения провайдера в журнал не пишутся.
