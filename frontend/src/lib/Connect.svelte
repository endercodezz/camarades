<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  // Ready-to-copy client settings. The key itself is never stored in the
  // browser: examples read it from CAMARADES_API_KEY. Without keys the block
  // is shown on the public page before sign-in.
  let { models = [], keys }: { models?: string[]; keys?: number } = $props();
  const base = location.origin + "/v1";
  const model = $derived(models[0] ?? "MODEL");
  const curl = $derived(
    `curl ${base}/chat/completions \\
  -H "Authorization: Bearer $CAMARADES_API_KEY" \\
  -H 'Content-Type: application/json' \\
  -d '{"model":"${model}","messages":[{"role":"user","content":"Hello"}]}'`,
  );
  const opencode = `{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "camarades": {
      "name": "Camarades",
      "env": ["CAMARADES_API_KEY"],
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": "${base}" },
      "discovery": { "format": "openai" }
    }
  }
}`;
  let copied = $state("");
  async function copy(id: string, text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = id;
    } catch {
      copied = "";
    }
  }
</script>

{#snippet block(id: string, title: string, text: string)}
  <div class="snippet">
    <div class="row">
      <b>{title}</b>
      <button onclick={() => copy(id, text)}>
        <Icon name={copied === id ? "check" : "copy"} size={16} />{copied === id
          ? t("Copied")
          : t("Copy")}
      </button>
    </div>
    <pre><code>{text}</code></pre>
  </div>
{/snippet}

<section id="connect" class="box">
  <div class="box-title">
    <Icon name="key" size={16} /><b>{t("Connect a client")}</b>
  </div>
  <div class="prose">
    <p>
      {keys === undefined
        ? t("Point your client to this address and use your personal key.")
        : keys
          ? t(
              "Use the key you saved when it was issued. Camarades cannot show it again.",
            )
          : t("You have no API key yet. Ask your administrator to issue one.")}
      {t("Put it in the CAMARADES_API_KEY environment variable.")}
    </p>
    {@render block("base", t("Client base URL"), base)}
    {@render block("curl", "curl", curl)}
    {@render block("opencode", "OpenCode · opencode.jsonc", opencode)}
  </div>
</section>

<style>
  .snippet + .snippet,
  .prose > p + .snippet {
    margin-top: 12px;
  }
  .snippet .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    margin-bottom: 6px;
  }
  pre {
    margin: 0;
    padding: 12px;
    overflow-x: auto;
    border: var(--border);
    border-radius: var(--radius);
    background: var(--subtle);
    font-size: 12px;
  }
</style>
