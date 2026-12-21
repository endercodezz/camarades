<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  let { title, text }: { title: string; text: string } = $props();
  let state = $state<"" | "Copied" | "Copy failed">("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      state = "Copied";
      setTimeout(() => (state = ""), 2200);
    } catch {
      state = "Copy failed";
    }
  }
</script>

<div class="snippet">
  <div class="row">
    <b>{title}</b>
    <button type="button" onclick={copy}>
      <Icon name={state === "Copied" ? "check" : "copy"} size={16} />{state
        ? t(state)
        : t("Copy")}
    </button>
  </div>
  <pre><code>{text}</code></pre>
</div>

<style>
  .snippet {
    min-width: 0;
    margin-top: 12px;
  }
  .row {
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
