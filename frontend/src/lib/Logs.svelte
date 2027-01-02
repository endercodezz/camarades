<script lang="ts">
  import { locale, t } from "./i18n.svelte";
  import type { Entry } from "./api";
  import { formatDateTime } from "./format";
  import { addedRows } from "./motion";
  import { explain } from "./logReasons";
  const highlight = addedRows();
  let { entries, filter = false }: { entries: Entry[]; filter?: boolean } =
    $props();
  let failedOnly = $state(false);
  const failed = (e: Entry) => e.status === null || e.status >= 400;
  const shown = $derived(failedOnly ? entries.filter(failed) : entries);
</script>

{#if filter && entries.length}
  <label class="check">
    <input type="checkbox" bind:checked={failedOnly} />{t("Errors only")} ·
    {entries.filter(failed).length}
  </label>
{/if}
{#if shown.length}
  <div class="scroll">
    <table>
      <thead>
        <tr>
          <th>{t("Time")}</th><th>{t("Key")}</th><th>{t("Model")}</th><th>
            {t("Endpoint")}
          </th><th>
            {t("Status")}
          </th><th>{t("Duration")}</th><th>{t("Tokens")}</th><th>{t("Reason")}</th>
        </tr>
      </thead>
      <tbody>
        {#each shown as e (e.id)}
          <tr {@attach highlight}>
            <td>{formatDateTime(e.started)}</td><td data-label={t("Key")}>
              {e.name} · {e.member}
            </td><td data-label={t("Model")}><code>{e.model}</code></td><td
              data-label={t("Endpoint")}
            >
              <code>{e.endpoint}</code>
            </td><td
              data-label={t("Status")}
              class={{ bad: (e.status ?? 0) >= 400 }}
            >
              {e.status ?? t("Unfinished")}
            </td><td data-label={t("Duration")}>
              {e.ms === null ? "—" : e.ms + " " + t("ms")}
            </td><td data-label={t("Tokens")}>
              {e.tokens?.toLocaleString(locale.code) ?? "—"}
            </td><td data-label={t("Reason")} class="reason">
              {#each [explain(e)] as r}{#if r}
                  {#if r.title}<b class={{ bad: failed(e) }}>{r.title}</b>{/if}
                  {#if r.hint}<small>{r.hint}</small>{/if}
                  {#each r.notes as n}<small class="note">{n}</small>{/each}
                {:else}—{/if}{/each}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else if failedOnly}<p class="empty">{t("No failed requests.")}</p>
{:else}<p class="empty">
    {t(
      "No requests yet. Activity will appear here when a client uses a model.",
    )}
  </p>{/if}

<style>
  .reason {
    white-space: normal;
    min-width: 220px;
    max-width: 420px;
  }
  .reason b,
  .reason small {
    display: block;
  }
  .reason small {
    color: var(--muted);
    font-size: 12px;
    line-height: 1.4;
  }
  .reason .note {
    font-family: ui-monospace, "Cascadia Code", Consolas, monospace;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 8px;
    max-width: none;
    margin-bottom: 12px;
  }
  .check input {
    width: auto;
    min-height: 0;
  }
</style>
