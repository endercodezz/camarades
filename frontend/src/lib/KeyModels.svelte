<script lang="ts">
  import { t } from "./i18n.svelte";
  import type { Model } from "./api";
  // The models one API key may use. null means every model of the team.
  let {
    models,
    value = $bindable(),
  }: { models: Model[]; value: number[] | null } = $props();
  function toggle(id: number, on: boolean) {
    const rest = (value ?? []).filter((x) => x !== id);
    value = on ? [...rest, id] : rest;
  }
</script>

<fieldset class="key-models">
  <legend class="visually-hidden">{t("Models of the key")}</legend>
  <label>
    <input
      type="checkbox"
      checked={value === null}
      onchange={(e) => (value = e.currentTarget.checked ? null : [])}
    />{t("All models of the team, including new ones")}
  </label>
  {#if value !== null}
    {#each models as m (m.id)}
      <label>
        <input
          type="checkbox"
          checked={value.includes(m.id)}
          onchange={(e) => toggle(m.id, e.currentTarget.checked)}
        /><code>
          {m.name}
        </code>
      </label>
    {/each}
    {#if !value.length}
      <span class="hint">{t("Select at least one model.")}</span>
    {/if}
  {/if}
</fieldset>

<style>
  fieldset {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    border: 0;
    margin: 0;
    padding: 0;
  }
  label {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  label:first-of-type,
  .hint {
    flex-basis: 100%;
  }
  input {
    flex: none;
    width: auto;
    min-height: 0;
  }
</style>
