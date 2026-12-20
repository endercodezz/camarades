<script lang="ts">
  import { locale } from "./i18n.svelte";
  let { page }: { page: string } = $props();
  const ru = $derived(locale.code === "ru");
  const privacy = $derived(ru ? "Конфиденциальность и cookies" : "Privacy and cookies");
  const terms = $derived(ru ? "Условия использования" : "Terms of use");
  const repo = "https://github.com/endercodezz/camarades";
  const key = "camarades.storageNotice.v1";
  let visible = $state(!localStorage.getItem(key));
  function dismiss() {
    visible = false;
    localStorage.setItem(key, "1");
  }
</script>

{#if page}
  <main class="wrap legal">
    <a href="#top">← Camarades</a>
    <h1>{page === "#privacy" ? privacy : terms}</h1>
    {#if page === "#privacy"}
      <p>{ru
        ? "Camarades не использует cookies. В браузере остаются язык, тема и отметка о закрытии этого уведомления. Токен панели хранится в памяти до выхода или перезагрузки страницы."
        : "Camarades uses no cookies. Your browser saves the language, theme and notice dismissal. The dashboard token stays in memory until you sign out or reload."}</p>
      <p>{ru
        ? "Сервер хранит учётные записи, хеши паролей, данные сеансов и зашифрованные секреты. В журнале за 30 дней видны идентификатор ключа, модель, маршрут, время, длительность, статус, списание квоты и причина ошибки. Тексты запросов и ответов в журнал не попадают."
        : "The server stores accounts, password hashes, session records and encrypted secrets. The 30-day log includes key ID, model, route, time, duration, status, quota charge and error reason. It excludes prompts and responses."}</p>
      <p>{ru
        ? "Провайдер модели получает содержимое запроса, включая историю, отправленную клиентом. Уточните у администратора условия хранения у провайдера и сроки хранения резервных копий."
        : "Model providers receive your request, including any history sent by your client. Ask your administrator about provider retention and backup schedules."}</p>
    {:else}
      <p>{ru
        ? "Доступ выдаёт администратор команды. Используйте только свой ключ, соблюдайте квоты и правила провайдера. Передавайте только данные, которыми вправе делиться с провайдером."
        : "Your team administrator grants access. Use only your own key, respect quotas and provider rules, and send only data you may share with the provider."}</p>
      <p>{ru
        ? "Если ключ раскрыт, сразу сообщите администратору для его отключения. Проверяйте ответы модели перед использованием."
        : "If your key is exposed, contact the administrator immediately to disable it. Verify model answers before using them."}</p>
    {/if}
    <small>{ru
      ? "Это шаблон. Администратор сервера отвечает за соответствие законам своей юрисдикции."
      : "This is a template. The server administrator is responsible for compliance with local laws."}</small>
  </main>
{/if}
<footer class="wrap public-links">
  <a href="#privacy">{privacy}</a>
  <a href="#terms">{terms}</a>
  <span>
    <a href={repo} target="_blank" rel="noopener noreferrer">GitHub</a>
    · <a href={repo + "/blob/main/LICENSE"} target="_blank" rel="noopener noreferrer">GPL-3.0</a>
  </span>
</footer>
{#if visible}
  <aside class="box wrap storage">
    <span>{ru ? "Браузер запоминает язык, тему и закрытие уведомления. Cookies не используются." : "Your browser remembers language, theme and notice dismissal. No cookies are used."}
      <a href="#privacy">{ru ? "Подробнее" : "Details"}</a>
    </span>
    <button onclick={dismiss}>{ru ? "Понятно" : "Got it"}</button>
  </aside>
{/if}

<style>
  .legal { max-width: 46rem; line-height: 1.65; padding-block: 3rem; }
  .legal p, h1 { margin-block: 1rem; }
  h1 { font-size: clamp(1.25rem, 4vw, 2rem); overflow-wrap: anywhere; }
  .public-links, .storage { display: flex; align-items: center; gap: .75rem 1.25rem; flex-wrap: wrap; font-size: .875rem; }
  .public-links { padding-block: 1.5rem; }
  .storage { position: sticky; bottom: .75rem; padding: 1rem; z-index: 4; }
  .storage span { flex: 1 1 15rem; }
  a { text-decoration: underline; text-underline-offset: .2em; }
</style>
