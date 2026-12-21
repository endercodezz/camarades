<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import ClientSetup from "./ClientSetup.svelte";

  let {
    secret,
    password,
    dismiss,
  }: { secret: string; password: boolean; dismiss: () => void } = $props();
  let state = $state<"Copy" | "Copying…" | "Copied" | "Copy failed">("Copy");

  async function copy() {
    state = "Copying…";
    try {
      await navigator.clipboard.writeText(secret);
      state = "Copied";
    } catch {
      state = "Copy failed";
    }
  }
</script>

<section
  class="secret"
  {@attach (node) => node.scrollIntoView({ block: "nearest" })}
>
  <strong>
    {password
      ? t("Save this password now. It appears once.")
      : t("Save this key now. It appears once.")}
  </strong>
  <code>{secret}</code>
  <div class="actions">
    <button class="primary" onclick={copy} disabled={state === "Copying…"}>
      <Icon name={state === "Copied" ? "check" : "copy"} size={16} />
      {t("Copy")}
    </button>
    <button onclick={dismiss}>{t("Dismiss")}</button>
    <span role="status" class={{ bad: state === "Copy failed" }}>
      {state === "Copy" ? "" : t(state)}
    </span>
  </div>
  {#if !password}
    <p class="next">
      {t(
        "Connect OpenCode with this key: run the command yourself or send it to the member. It works once.",
      )}
    </p>
    <ClientSetup {secret} />
  {/if}
</section>

<style>
  .next {
    margin: 16px 0 12px;
  }
</style>
