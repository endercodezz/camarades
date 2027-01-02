<script lang="ts">
  import { t } from "./i18n.svelte";
  let { page }: { page: string } = $props();
  const repo = "https://github.com/endercodezz/camarades";
</script>

{#if page}
  <main class="wrap legal">
    <a href="#top">← Camarades</a>
    <h1>{page === "#privacy" ? t("Privacy and cookies") : t("Terms of use")}</h1>
    {#if page === "#privacy"}
      <p>{t("Camarades uses no cookies. Your browser saves only the language and theme you choose. The dashboard token stays in memory until you sign out or reload.")}</p>
      <p>{t("The server stores accounts, password hashes, session records and encrypted secrets. The 30-day log includes key ID, model, route, time, duration, status, quota charge and error reason. It excludes prompts and responses.")}</p>
      <p>{t("Model providers receive your request, including any history sent by your client. Ask your administrator about provider retention and backup schedules.")}</p>
    {:else}
      <p>{t("Your team administrator grants access. Use only your own key, respect quotas and provider rules, and send only data you may share with the provider.")}</p>
      <p>{t("If your key is exposed, contact the administrator immediately to disable it. Verify model answers before using them.")}</p>
    {/if}
    <small>{t("This is a template. The server administrator is responsible for compliance with local laws.")}</small>
  </main>
{/if}
<footer class="wrap public-links">
  <a href="#privacy">{t("Privacy and cookies")}</a>
  <a href="#terms">{t("Terms of use")}</a>
  <span>
    <a href={repo} target="_blank" rel="noopener noreferrer">GitHub</a>
    · <a href={repo + "/blob/main/LICENSE"} target="_blank" rel="noopener noreferrer">GPL-3.0</a>
  </span>
</footer>

<style>
  .legal { max-width: 46rem; line-height: 1.65; padding-block: 3rem; }
  .legal p, h1 { margin-block: 1rem; }
  h1 { font-size: clamp(1.25rem, 4vw, 2rem); overflow-wrap: anywhere; }
  .public-links { display: flex; align-items: center; gap: .75rem 1.25rem; flex-wrap: wrap; font-size: .875rem; }
  .public-links { padding-block: 1.5rem; }
  a { text-decoration: underline; text-underline-offset: .2em; }
</style>
