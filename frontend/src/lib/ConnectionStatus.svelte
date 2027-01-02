<script lang="ts">
  import { t } from "./i18n.svelte";
  import { formatDateTime } from "./format";
  import { messages, type Diagnosis } from "./diagnostics";

  let { result }: { result: Diagnosis } = $props();
  const label = $derived(messages[result.reason][0]);
  const hint = $derived(messages[result.reason][1]);
  const detail = $derived(
    [
      result.backup && t("Primary"),
      result.backup && t(label),
      result.event?.http &&
        result.event.http >= 400 &&
        `HTTP ${result.event.http}`,
    ]
      .filter(Boolean)
      .join(" · "),
  );
</script>

<div class="diagnosis">
  <span
    class={[
      "status",
      {
        enabled: result.reason === "ok" || result.backup === "ok",
        problem:
          !result.backup &&
          ["auth", "billing", "network", "timeout", "service"].includes(
            result.reason,
          ),
      },
    ]}
  >
    {result.backup === "ok"
      ? t("Backup available")
      : result.backup
        ? t("Backup untested")
        : t(label)}
  </span>
  {#if detail}<small>{detail}</small>{/if}
  {#if result.event?.at}
    <small>
      {t("Last event")} ·
      <time datetime={result.event.at}>{formatDateTime(result.event.at)}</time>
    </small>
  {/if}
  {#if result.until}
    <small>
      {t("Retry after")}
      <time datetime={result.until}>{formatDateTime(result.until)}</time>
    </small>
  {/if}
  {#if hint}<small>{t(hint)}</small>{/if}
</div>

<style>
  .diagnosis {
    display: grid;
    justify-items: start;
    gap: 3px;
    max-width: 17rem;
    min-width: min(12rem, 100%);
  }
  .status {
    white-space: normal;
  }
  .problem {
    color: var(--error);
    border-color: color-mix(in srgb, var(--error) 35%, transparent);
  }
  small {
    color: var(--muted);
    line-height: 1.45;
  }
</style>
