<script lang="ts">
  import { t, locale } from "./i18n.svelte";
  import Meter from "./Meter.svelte";
  import Icon from "./Icon.svelte";
  // One daily limit row, shared by the member overview and the administrator usage page.
  let {
    name,
    used,
    daily,
    tokens,
    tokenDaily,
    icon,
    id,
    ...rest
  }: {
    name: string;
    used: number;
    daily: number | null;
    tokens: number;
    tokenDaily: number | null;
    icon: string;
    id?: number;
  } = $props();
  const n = (v: number) => v.toLocaleString(locale.code);
</script>

<div class="quota" {...rest}>
  <Icon name={icon} size={16} />
  <b>{id === undefined ? name : `${name} · ${id}`}</b>
  {#if daily === null}
    <Meter label={name} max={1} value={0} />
    <span>{n(used)} / ∞</span>
    <small>{t("No limit")}</small>
  {:else}
    <Meter label={name} max={daily} value={used} />
    <span>{n(used)} / {n(daily)}</span>
    <small>{n(Math.max(0, daily - used))} {t("left")}</small>
  {/if}
  {#if tokens || tokenDaily !== null}
    <small class="tokens">
      {t("Tokens")} · {n(tokens)}{tokenDaily === null
        ? ""
        : ` / ${n(tokenDaily)} · ${n(Math.max(0, tokenDaily - tokens))} ${t("left")}`}
    </small>
  {/if}
</div>
