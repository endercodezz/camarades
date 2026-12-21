<script lang="ts">
  import { t } from "./i18n.svelte";
  import type { Model, Provider } from "./api";
  // Backup provider keys of a model, tried in order once earlier keys reach a limit.
  let {
    model,
    providers,
    save,
  }: {
    model: Model;
    providers: Provider[];
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  type Link = { provider: number; name: string; upstream: string };
  let list = $state<Link[]>([]);
  let pick = $state<number>();
  // Start from the saved chain each time the snapshot changes.
  $effect(() => {
    list = model.fallbacks.map((f) => ({ ...f, upstream: f.upstream ?? "" }));
  });
  const candidates = $derived(
    providers.filter(
      (p) =>
        (p.protocol === "openai" || p.protocol === "anthropic") &&
        p.status === "approved" &&
        p.id !== model.providerId &&
        !list.some((l) => l.provider === p.id),
    ),
  );
  function move(i: number, by: number) {
    const next = [...list];
    [next[i], next[i + by]] = [next[i + by], next[i]];
    list = next;
  }
  function add() {
    const p = providers.find((p) => p.id === pick);
    if (p) list = [...list, { provider: p.id, name: p.name, upstream: "" }];
    pick = undefined;
  }
  function store() {
    save("models/" + model.id, "PATCH", {
      fallbacks: list.map((l) => ({
        provider: l.provider,
        upstream: l.upstream.trim(),
      })),
    });
  }
</script>

<details class="fallbacks">
  <summary>
    {t("Backup keys")}{model.fallbacks.length
      ? ` · ${model.fallbacks.length}`
      : ""}
  </summary>
  <p class="hint">
    {t(
      "When a key reaches its limit, the request moves to the next one in this order. The model name stays the same.",
    )}
  </p>
  <ol>
    <li><strong>{model.provider}</strong> · {t("main")}</li>
    {#each list as link, i (link.provider)}
      <li>
        {link.name}
        <input
          aria-label={t("Upstream ID (optional)") + " · " + link.name}
          placeholder={t("Upstream ID (optional)")}
          bind:value={link.upstream}
        />
        <button
          type="button"
          disabled={i === 0}
          aria-label={t("Move up")}
          onclick={() => move(i, -1)}>↑</button
        >
        <button
          type="button"
          disabled={i === list.length - 1}
          aria-label={t("Move down")}
          onclick={() => move(i, 1)}>↓</button
        >
        <button
          type="button"
          aria-label={t("Remove") + " " + link.name}
          onclick={() => (list = list.filter((_, j) => j !== i))}>×</button
        >
      </li>
    {/each}
  </ol>
  <div class="row">
    {#if candidates.length && list.length < 8}
      <select bind:value={pick} aria-label={t("Add backup key")}>
        <option disabled value={undefined}>{t("Add backup key")}</option>
        {#each candidates as p}<option value={p.id}>{p.name}</option>{/each}
      </select>
      <button type="button" disabled={pick === undefined} onclick={add}>
        {t("Add")}
      </button>
    {/if}
    <button type="button" class="primary" onclick={store}>{t("Save")}</button>
  </div>
</details>

<style>
  .fallbacks {
    margin-top: 6px;
  }
  ol {
    margin: 6px 0;
    padding-left: 20px;
  }
  li {
    margin: 4px 0;
  }
  li input {
    width: 160px;
    margin: 0 4px;
  }
  .row {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .row select {
    width: auto;
  }
</style>
