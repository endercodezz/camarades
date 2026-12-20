<script lang="ts">
  import type { Quota } from "./api";
  import { t, locale } from "./i18n.svelte";
  import Meter from "./Meter.svelte";
  import Icon from "./Icon.svelte";
  import { addedRows } from "./motion";
  type Limit = Quota & { name: string; id?: number };
  let { team, models, keys }: { team: Limit; models: Limit[]; keys: Limit[] } =
    $props();
  const highlight = addedRows();
</script>

{#snippet meter(q: Limit, icon: string)}
  <div class="quota" {@attach highlight}>
    <Icon name={icon} size={16} />
    <b>
      {q.name}{#if icon === "key"}
        · {q.id}{/if}
    </b>
    <Meter label={q.name} max={q.daily} value={q.used} />
    <span>
      {q.used.toLocaleString(locale.code)} / {q.daily.toLocaleString(
        locale.code,
      )}
    </span>
    <small>
      {Math.max(0, q.daily - q.used).toLocaleString(locale.code)}
      {t("left")}
    </small>
  </div>
{/snippet}
<section class="box quotas">
  <div class="box-title">
    <Icon name="team" size={16} /><b>{t("Team requests today")}</b>
  </div>
  {@render meter(team, "team")}
  <div class="box-title" id="models">
    <b>{t("Shared models")}</b><span class="badge">{models.length}</span>
  </div>
  {#each models as m (m.name)}{@render meter(m, "proxy")}{:else}<p>
      {t("No models configured.")}
    </p>{/each}
  <div class="box-title" id="keys">
    <b>{t("API Keys")}</b><span class="badge">{keys.length}</span>
  </div>
  {#each keys as k (k.id)}{@render meter(k, "key")}{:else}<p>
      {t("No keys issued.")}
    </p>{/each}
</section>
