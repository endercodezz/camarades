<script lang="ts">
  import type { Quota } from "./api";
  import { t } from "./i18n.svelte";
  import QuotaRow from "./QuotaRow.svelte";
  import Icon from "./Icon.svelte";
  import { addedRows } from "./motion";
  type Limit = Quota & { name: string; id?: number };
  let { team, models, keys }: { team: Limit; models: Limit[]; keys: Limit[] } =
    $props();
  const highlight = addedRows();
</script>

{#snippet meter(q: Limit, icon: string)}
  <QuotaRow
    {@attach highlight}
    name={q.name}
    used={q.used}
    daily={q.daily}
    tokens={q.tokens}
    tokenDaily={q.tokenDaily}
    {icon}
    id={icon === "key" ? q.id : undefined}
  />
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
