<script lang="ts">
  import { t } from "./i18n.svelte";
  import type { Entry } from "./api";
  import { formatDateTime } from "./format";
  import { addedRows } from "./motion";
  const highlight = addedRows();
  let { entries }: { entries: Entry[] } = $props();
</script>

{#if entries.length}
  <div class="scroll">
    <table>
      <thead>
        <tr>
          <th>{t("Time")}</th><th>{t("Key")}</th><th>{t("Model")}</th><th>
            {t("Endpoint")}
          </th><th>
            {t("Status")}
          </th><th>{t("Duration")}</th>
        </tr>
      </thead>
      <tbody>
        {#each entries as e (e.id)}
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
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else}<p class="empty">
    {t(
      "No requests yet. Activity will appear here when a client uses a model.",
    )}
  </p>{/if}
