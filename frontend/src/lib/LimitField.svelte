<script lang="ts">
  import { t } from "./i18n.svelte";
  // A daily limit for a team or API key, with a switch that removes it.
  // The form reads it with limitFrom: "daily" is left out while unlimited.
  let {
    value,
    label,
    hint,
    hideLabel = false,
  }: {
    value: number | null;
    label: string;
    hint?: string;
    hideLabel?: boolean;
  } = $props();
  // The field starts from the saved value; a keyed parent resets it.
  // svelte-ignore state_referenced_locally
  let open = $state(value === null);
  // svelte-ignore state_referenced_locally
  const start = value ?? 1000;
</script>

<label class="limit-field">
  <span class={{ "visually-hidden": hideLabel }}>{label}</span><input
    name="daily"
    type="number"
    min="1"
    required={!open}
    disabled={open}
    value={start}
  />
  {#if hint}<span class="hint">{hint}</span>{/if}
</label>
<label class="unlimited">
  <input type="checkbox" name="unlimited" bind:checked={open} />{t("No limit")}
</label>

<style>
  .unlimited {
    display: flex;
    flex: 0 0 auto;
    align-items: center;
    gap: 8px;
    min-height: 40px;
    white-space: nowrap;
  }
  .unlimited input {
    width: auto;
    min-height: 0;
  }
  .limit-field input:disabled {
    opacity: 0.5;
  }
</style>
