<script lang="ts">
  import type { Member, Quota } from "./api";
  import { t } from "./i18n.svelte";
  let { info }: { info: Member } = $props();
</script>

{#snippet meter(q: Quota & { name: string })}
  <div class="day">
    <b>{q.name}</b><progress max={q.daily} value={q.used}></progress><span>
      {q.used} / {q.daily}
    </span><b>{Math.max(0, q.daily - q.used)} {t("left")}</b>
  </div>
{/snippet}
<h1>{info.name}</h1>
<p>{t("Gateway requests today. Shared limits reset at 00:00 UTC.")}</p>
<h2>{t("Team")}</h2>
{@render meter(info.team)}
<h2>{t("Shared models")}</h2>
{#each info.models as m}{@render meter(m)}{:else}<p>
    {t("No models configured.")}
  </p>{/each}
<h2>{t("My API keys")}</h2>
{#each info.keys as k}{@render meter({
    ...k,
    name: k.name + " · " + k.id,
  })}{:else}<p>{t("No keys issued.")}</p>{/each}
<h2>{t("Client base URL")}</h2>
<code>{location.origin}/v1</code>
