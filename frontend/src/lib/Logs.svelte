<script lang="ts">
  import { t } from "./i18n.svelte";
  import type { Entry } from "./api";
  import { formatDateTime } from "./format";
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
        {#each entries as e}
          <tr>
            <td>{formatDateTime(e.started)}</td><td>
              {e.name} · {e.member}
            </td><td><code>{e.model}</code></td><td>{e.endpoint}</td><td
              class={{ bad: (e.status ?? 0) >= 400 }}
            >
              {e.status ?? t("Unfinished")}
            </td><td>{e.ms === null ? "—" : e.ms + " " + t("ms")}</td>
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
