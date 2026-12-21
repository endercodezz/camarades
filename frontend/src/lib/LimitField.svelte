<script lang="ts">
  import { t } from "./i18n.svelte";
  // A daily limit for a team, model or API key, with a switch that removes it.
  // The form reads it with limitFrom: "daily" is left out while unlimited.
  let {
    value,
    label,
    hideLabel = false,
  }: {
    value: number | null;
    label: string;
    hideLabel?: boolean;
  } = $props();
  // Refresh both controls when another view changes the saved limit.
  let open = $derived(value === null);
</script>

<label class="limit-field">
  <span class={{ "visually-hidden": hideLabel }}>{label}</span><input
    name="daily"
    type="number"
    min="1"
    required={!open}
    disabled={open}
    max="2147483647"
    value={value ?? 1000}
  />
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
