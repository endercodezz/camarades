import { locale } from "./i18n.svelte";
import type { Entry } from "./api";

// [English, Russian]. Reasons are gateway phrases stored in the request log.
type Text = readonly [string, string];
const pick = ([en, ru]: Text) => (locale.code === "ru" ? ru : en);

const known: Record<string, { title: Text; hint: Text }> = {
  "Key daily limit reached": {
    title: ["Personal key limit reached", "Исчерпан личный лимит ключа"],
    hint: [
      "Raise the key limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит ключа в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Team daily limit reached": {
    title: ["Team limit reached", "Исчерпан лимит команды"],
    hint: [
      "Raise the team limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит команды в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Model daily limit reached": {
    title: ["Model limit reached", "Исчерпан лимит модели"],
    hint: [
      "Raise the model limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит модели в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Key daily token limit reached": {
    title: ["Key token limit reached", "Исчерпан лимит токенов ключа"],
    hint: [
      "Raise the key token limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит токенов ключа в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Team daily token limit reached": {
    title: ["Team token limit reached", "Исчерпан лимит токенов команды"],
    hint: [
      "Raise the team token limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит токенов команды в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Model daily token limit reached": {
    title: ["Model token limit reached", "Исчерпан лимит токенов модели"],
    hint: [
      "Raise the model token limit in Team → Limits or wait for 00:00 UTC.",
      "Поднимите лимит токенов модели в «Команда → Лимиты» или дождитесь 00:00 UTC.",
    ],
  },
  "Token usage not reported": {
    title: ["Tokens not counted", "Токены не посчитаны"],
    hint: [
      "The provider did not report usage, so this request did not reduce the token limit.",
      "Провайдер не сообщил расход, поэтому запрос не уменьшил лимит токенов.",
    ],
  },
  "Model unavailable for this endpoint": {
    title: ["Model unavailable here", "Модель недоступна по этому адресу"],
    hint: [
      "Check that the model is published for the key’s team, enabled and allowed for this key. Anthropic models do not serve /v1/responses; embeddings need an OpenAI-compatible provider.",
      "Проверьте, что модель опубликована для команды ключа, включена и разрешена этому ключу. Модели Anthropic не работают через /v1/responses, embeddings — только у OpenAI-совместимых провайдеров.",
    ],
  },
  "Invalid model or JSON": {
    title: ["Invalid JSON or model name", "Некорректный JSON или имя модели"],
    hint: [
      "The client sent a body the gateway cannot read. Check the client’s provider type.",
      "Клиент прислал тело, которое шлюз не понимает. Проверьте тип провайдера в настройках клиента.",
    ],
  },
  "Ambiguous model": {
    title: ["Model field repeated", "Поле model указано дважды"],
    hint: ["Send the model field once.", "Передайте поле model один раз."],
  },
  "Invalid request": {
    title: ["Request format not supported", "Формат запроса не поддерживается"],
    hint: [
      "Audio, files and structured output are not translated between APIs. Use plain text, images and tools.",
      "Аудио, файлы и response_format не переводятся между API. Используйте текст, картинки и инструменты.",
    ],
  },
  "prompt is too long: context_length_exceeded": {
    title: ["Conversation too long", "Диалог не помещается в контекст модели"],
    hint: [
      "Compact or restart the conversation, or pick a model with a larger context. OpenCode compacts it itself.",
      "Сократите или начните диалог заново либо выберите модель с большим контекстом. OpenCode сжимает диалог сам.",
    ],
  },
  "Too many concurrent requests for this key": {
    title: ["Too many parallel requests", "Слишком много одновременных запросов"],
    hint: [
      "One key serves eight requests at a time. Wait for the running ones or use another key.",
      "Один ключ обслуживает восемь запросов сразу. Дождитесь завершения или используйте другой ключ.",
    ],
  },
  "Cannot read request (8 MiB maximum)": {
    title: ["Request too large", "Слишком большой запрос"],
    hint: [
      "The body exceeds 8 MiB. Shorten the context or send smaller images.",
      "Тело больше 8 МиБ. Сократите контекст или уменьшите картинки.",
    ],
  },
  "Provider address in an internal network": {
    title: ["Provider address blocked", "Адрес провайдера заблокирован"],
    hint: [
      "The provider resolves to an internal network. Use a public HTTPS address or list the network in PROVIDER_ALLOWED_NETWORKS.",
      "Адрес провайдера ведёт во внутреннюю сеть. Укажите публичный HTTPS-адрес или добавьте сеть в PROVIDER_ALLOWED_NETWORKS.",
    ],
  },
  "Provider unavailable": {
    title: ["Provider unreachable", "Провайдер недоступен"],
    hint: [
      "Network, DNS or the provider address. Check the base URL and the server’s internet access.",
      "Сеть, DNS или адрес провайдера. Проверьте базовый URL и доступ сервера в интернет.",
    ],
  },
  "Provider timed out": {
    title: ["Provider timed out", "Провайдер не ответил вовремя"],
    hint: [
      "The provider is slow or overloaded. Retry later.",
      "Провайдер перегружен или медленно отвечает. Повторите позже.",
    ],
  },
  "Provider credentials unavailable": {
    title: [
      "Provider key unreadable",
      "Не удалось расшифровать ключ провайдера",
    ],
    hint: [
      "MASTER_KEY changed after the provider was added. Use “Replace key” in Providers and models.",
      "MASTER_KEY изменился после добавления провайдера. Нажмите «Заменить ключ» в «Провайдерах и моделях».",
    ],
  },
  "All ChatGPT accounts are paused": {
    title: ["All ChatGPT accounts paused", "Все аккаунты ChatGPT на паузе"],
    hint: [
      "Every account reached its limit. Wait for the reset shown in Providers and models or connect another account.",
      "Все аккаунты исчерпали лимит. Дождитесь сброса, указанного в «Провайдерах и моделях», или подключите ещё один аккаунт.",
    ],
  },
  "No ChatGPT account available": {
    title: ["No ChatGPT account", "Нет аккаунта ChatGPT"],
    hint: [
      "Connect a ChatGPT account or enable a disabled one in Providers and models.",
      "Подключите аккаунт ChatGPT или включите отключённый в «Провайдерах и моделях».",
    ],
  },
  "All Gemini accounts are paused": {
    title: ["All Gemini accounts paused", "Все аккаунты Gemini на паузе"],
    hint: [
      "Wait for the pause to end or check the Vertex AI project quota.",
      "Дождитесь конца паузы или проверьте квоту проекта Vertex AI.",
    ],
  },
  "All provider keys are paused": {
    title: ["All provider keys paused", "Все ключи провайдера на паузе"],
    hint: [
      "Every key of this model reached a limit. Wait for the reset shown in Providers and models or add a backup key to the model.",
      "Все ключи этой модели упёрлись в лимит. Дождитесь сброса, указанного в «Провайдерах и моделях», или добавьте модели резервный ключ.",
    ],
  },
  "All OpenCode accounts are paused": {
    title: ["All OpenCode accounts paused", "Все аккаунты OpenCode на паузе"],
    hint: [
      "Every OpenCode account of this plan reached a limit. Wait for the reset shown in Providers and models or connect another account.",
      "Все аккаунты OpenCode этого тарифа упёрлись в лимит. Дождитесь сброса, указанного в «Провайдерах и моделях», или подключите ещё один аккаунт.",
    ],
  },
  "No OpenCode account available": {
    title: ["No OpenCode account", "Нет аккаунта OpenCode"],
    hint: [
      "Enable an OpenCode provider of this plan in Providers and models.",
      "Включите провайдера OpenCode этого тарифа в «Провайдерах и моделях».",
    ],
  },
  "All Antigravity accounts are paused": {
    title: [
      "All Antigravity accounts paused",
      "Все аккаунты Antigravity на паузе",
    ],
    hint: [
      "Every Antigravity account reached its limit for this model. Wait for the reset, use another model or connect one more account.",
      "Все аккаунты Antigravity исчерпали лимит этой модели. Дождитесь сброса, выберите другую модель или подключите ещё один аккаунт.",
    ],
  },
  "No Antigravity account available": {
    title: ["No Antigravity account", "Нет доступного аккаунта Antigravity"],
    hint: [
      "Connect or approve an Antigravity account for this team.",
      "Подключите или одобрите аккаунт Antigravity для этой команды.",
    ],
  },
  "No Gemini account available": {
    title: ["No Gemini account", "Нет доступного аккаунта Gemini"],
    hint: [
      "Connect or approve a Gemini account for this team.",
      "Подключите или одобрите аккаунт Gemini для этой команды.",
    ],
  },
  "Google OAuth is not configured": {
    title: ["Google OAuth unavailable", "Google OAuth недоступен"],
    hint: [
      "Check the OAuth client settings on the gateway.",
      "Проверьте настройки клиента OAuth на сервере шлюза.",
    ],
  },
  "Database unavailable": {
    title: ["Database unavailable", "База данных недоступна"],
    hint: [
      "Check the db container and its health check.",
      "Проверьте контейнер db и его проверку состояния.",
    ],
  },
  "Database operation failed": {
    title: ["Database error", "Ошибка базы данных"],
    hint: [
      "See the gateway container log.",
      "Смотрите журнал контейнера gateway.",
    ],
  },
};

const providerHints: Record<number, Text> = {
  400: [
    "Check the upstream model ID and request parameters.",
    "Проверьте ID модели у провайдера и параметры запроса.",
  ],
  401: [
    "The provider key is wrong or revoked. Use “Replace key” in Providers and models.",
    "Ключ провайдера неверен или отозван. Нажмите «Заменить ключ» в «Провайдерах и моделях».",
  ],
  402: ["The provider balance is empty.", "Закончился баланс у провайдера."],
  403: [
    "The provider key has no access to this model.",
    "У ключа провайдера нет доступа к этой модели.",
  ],
  404: [
    "The provider does not know this model. Check the upstream ID of the model.",
    "Провайдер не знает такую модель. Проверьте «ID у провайдера» у модели.",
  ],
  413: [
    "The request is too large for the model.",
    "Запрос слишком большой для модели.",
  ],
  429: [
    "Provider rate limit or quota. Wait or check the plan.",
    "Лимит или квота у провайдера. Подождите или проверьте тариф.",
  ],
};

export type Reason = { title: string; hint: string; notes: string[] };

// explain turns a log row into a short cause, a fix and extra notes.
export function explain(e: Entry): Reason | undefined {
  const parts = (e.detail ?? "").split("; ").filter(Boolean);
  let reason: Reason | undefined;
  const notes: string[] = [];
  for (const part of parts) {
    const k = known[part];
    const provider = /^Provider HTTP (\d+)\s*(.*)$/.exec(part);
    const chatgpt =
      /^(ChatGPT|Gemini|Antigravity|OpenCode|Provider key) (.+): (limit reached, switched|sign-in failed, skipped|key unavailable, skipped|no connection, switched|request not supported, skipped|HTTP (\d+), skipped)$/.exec(
        part,
      );
    const via = /^via (ChatGPT|Gemini|Antigravity|OpenCode|provider key) (.+)$/.exec(part);
    if (k && (!reason || part.endsWith("limit reached"))) {
      reason = { title: pick(k.title), hint: pick(k.hint), notes };
    } else if (provider) {
      const code = Number(provider[1]);
      reason = {
        title:
          pick(["Provider error", "Ошибка провайдера"]) +
          ` ${code}` +
          (provider[2] ? ` · ${provider[2]}` : ""),
        hint: pick(
          providerHints[code] ??
            (code >= 500
              ? [
                  "Provider-side failure. Retry later.",
                  "Сбой на стороне провайдера. Повторите позже.",
                ]
              : [
                  "See the provider documentation for this code.",
                  "Смотрите документацию провайдера по этому коду.",
                ]),
        ),
        notes,
      };
    } else if (chatgpt) {
      const what = chatgpt[4]
        ? pick(["HTTP ", "HTTP "]) +
          chatgpt[4] +
          pick([", skipped", ", пропущен"])
        : chatgpt[3].startsWith("limit")
          ? pick(["limit reached, switched", "лимит исчерпан, переключено"])
          : chatgpt[3].startsWith("key")
            ? pick(["key unavailable, skipped", "ключ недоступен, пропущен"])
            : chatgpt[3].startsWith("no")
              ? pick(["no connection, switched", "нет связи, переключено"])
              : chatgpt[3].startsWith("request")
                ? pick([
                    "request not supported, skipped",
                    "запрос не поддерживается, пропущен",
                  ])
                : pick(["sign-in failed, skipped", "вход не удался, пропущен"]);
      notes.push(`${chatgpt[1]} ${chatgpt[2]}: ${what}`);
    } else if (via) {
      notes.push(
        pick(["Served by ", "Ответил аккаунт "]) + `${via[1]} ${via[2]}`,
      );
    } else if (!k) {
      notes.push(part);
    }
  }
  if (!reason && e.status === 499)
    reason = {
      title: pick(["Client cancelled", "Клиент прервал запрос"]),
      hint: pick([
        "Stopped in the client or the connection dropped. The quota was charged.",
        "Отмена в клиенте или обрыв соединения. Квота уже списана.",
      ]),
      notes,
    };
  if (!reason && e.status === null)
    reason = {
      title: pick(["Not finished", "Не завершён"]),
      hint: pick([
        "Still running, or the server restarted during the request.",
        "Запрос ещё идёт или сервер перезапустился во время запроса.",
      ]),
      notes,
    };
  if (!reason && (e.status ?? 0) >= 400)
    reason = {
      title: pick(["Error", "Ошибка"]) + ` ${e.status}`,
      hint: "",
      notes,
    };
  if (!e.charged)
    notes.push(pick(["Quota not charged", "Квота не списана"]));
  return reason ?? (notes.length ? { title: "", hint: "", notes } : undefined);
}
