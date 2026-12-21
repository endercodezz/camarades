<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import ClientSetup from "./ClientSetup.svelte";
  import CodeBlock from "./CodeBlock.svelte";
  // Client settings. Examples read the key from CAMARADES_API_KEY. Without
  // keys the block is shown on the public page before sign-in.
  let { models = [], keys }: { models?: string[]; keys?: number } = $props();
  const base = location.origin + "/v1";
  const curl = $derived(
    `curl ${base}/chat/completions \\
  -H "Authorization: Bearer $CAMARADES_API_KEY" \\
  -H 'Content-Type: application/json' \\
  -d '{"model":"${models[0] ?? "MODEL"}","messages":[{"role":"user","content":"Hello"}]}'`,
  );
</script>

<section id="connect" class="box">
  <div class="box-title">
    <Icon name="key" size={16} /><b>{t("Connect a client")}</b>
  </div>
  <div class="prose">
    {#if keys}
      <h3>OpenCode</h3>
      <p>{t("One command connects OpenCode to all models of your key.")}</p>
      <ClientSetup />
      <h3>{t("Other clients")}</h3>
    {/if}
    <p>
      {keys === undefined
        ? t("Point your client to this address and use your personal key.")
        : keys
          ? t("Any client of the OpenAI or Anthropic API works with this address and your key.")
          : t("You have no API key yet. Ask your administrator to issue one.")}
      {t("Put it in the CAMARADES_API_KEY environment variable.")}
    </p>
    <CodeBlock title={t("Client base URL")} text={base} />
    <CodeBlock title="curl" text={curl} />
  </div>
</section>

<style>
  h3 {
    margin: 0 0 4px;
  }
  .prose > :global(.setup-client) {
    margin: 12px 0 24px;
  }
</style>
