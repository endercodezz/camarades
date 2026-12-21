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
  const saved = $derived<Link[]>(
    model.fallbacks.map((f) => ({ ...f, upstream: f.upstream ?? "" })),
  );
  // A draft lives until it is saved or cancelled. A snapshot refresh, which
  // follows any other action in the panel, must not discard it.
  let draft = $state<Link[]>();
  const list = $derived(draft ?? saved);
  let pick = $state<number>();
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
    const next = list.map((l) => ({ ...l }));
    [next[i], next[i + by]] = [next[i + by], next[i]];
    draft = next;
  }
  function add() {
    const p = providers.find((p) => p.id === pick);
    if (p) draft = [...list, { provider: p.id, name: p.name, upstream: "" }];
    pick = undefined;
  }
  function rename(i: number, upstream: string) {
    draft = list.map((l, j) => (j === i ? { ...l, upstream } : l));
  }
  async function store() {
    const done = await save("models/" + model.id, "PATCH", {
      fallbacks: list.map((l) => ({
        provider: l.provider,
        upstream: l.upstream.trim(),
      })),
    });
    // The saved list now comes from the fresh snapshot.
    if (done) draft = undefined;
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
          value={link.upstream}
          oninput={(e) => rename(i, e.currentTarget.value)}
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
          onclick={() => (draft = list.filter((_, j) => j !== i))}>×</button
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
    {#if draft}
      <button type="button" class="primary" onclick={store}>{t("Save")}</button>
      <button type="button" onclick={() => (draft = undefined)}>
        {t("Cancel")}
      </button>
      <span class="hint" role="status">{t("Unsaved changes")}</span>
    {/if}
  </div>
  {#if model.fallbacks.length}
    <label class="balance">
      <input
        type="checkbox"
        checked={model.balance}
        onchange={async (e) => {
          const field = e.currentTarget;
          if (
            !(await save("models/" + model.id, "PATCH", {
              balance: field.checked,
            }))
          )
            field.checked = model.balance;
        }}
      />
      <span>
        {t("Spread members over these keys")}
        <span class="hint">
          {t(
            "Each personal key keeps its provider key, and the others stay its backups. Use it for keys of one service with separate limits.",
          )}
        </span>
      </span>
    </label>
  {/if}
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
  .row .hint {
    align-self: center;
  }
  .balance {
    display: flex;
    align-items: start;
    gap: 8px;
    margin-top: 12px;
    max-width: 36rem;
  }
  .balance input {
    flex: none;
    width: auto;
    min-height: 0;
    margin-top: 3px;
  }
  .balance .hint {
    display: block;
  }
</style>
