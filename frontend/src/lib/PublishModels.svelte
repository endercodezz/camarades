<script lang="ts">
  import { onDestroy } from "svelte";
  import { limitFrom, request, RequestError, type Listed, type Model } from "./api";
  import { t, message } from "./i18n.svelte";

  // Lists what a provider offers and publishes many models to a team at once.
  let {
    token,
    provider,
    team,
    published,
    save,
  }: {
    token: string;
    provider: number;
    team: number;
    published: Model[];
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();

  // A request body to the gateway is limited to 16 KB.
  const batch = 200;
  let models = $state<Listed[]>(),
    chosen = $state<string[]>([]),
    filter = $state(""),
    error = $state(""),
    busy = $state(false);
  const taken = $derived(
    new Set(published.filter((m) => m.team === team).map((m) => m.name)),
  );
  const free = $derived(chosen.filter((id) => !taken.has(id)));
  const shown = $derived(
    models?.filter((m) => m.id.toLowerCase().includes(filter.toLowerCase())),
  );
  const controller = new AbortController();
  onDestroy(() => controller.abort());

  async function load() {
    busy = true;
    error = "";
    try {
      models = await request<Listed[]>(
        token,
        "providers/" + provider + "/models",
        "POST",
        {},
        controller.signal,
      );
      chosen = models.filter((m) => m.chat).map((m) => m.id);
    } catch (e) {
      models = undefined;
      error = e instanceof RequestError ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }
  async function publish(form: HTMLFormElement) {
    const limit = form.querySelector<HTMLInputElement>('input[type="number"]');
    if (limit && !limit.reportValidity()) return;
    const values = limitFrom(form),
      ids = free,
      target = team;
    busy = true;
    for (let i = 0; i < ids.length; i += batch) {
      const done = await save("providers/" + provider + "/publish", "POST", {
        team: target,
        models: ids.slice(i, i + batch),
        ...values,
      });
      if (!done) break;
    }
    busy = false;
  }
</script>

<div class="publish">
  <button type="button" disabled={busy} onclick={load}>
    {busy ? t("Checking…") : t("Show the provider’s models")}
  </button>
  <span role="status">
    {#if error}{message(error)}{:else if models && !models.length}{t(
        "The provider lists no models.",
      )}{/if}
  </span>
  {#if models?.length && shown}
    <div class="tools">
      <input
        type="search"
        aria-label={t("Find a model")}
        placeholder={t("Find a model")}
        bind:value={filter}
        onkeydown={(e) => e.key === "Enter" && e.preventDefault()}
      />
      <button
        type="button"
        onclick={() =>
          (chosen = [...new Set([...chosen, ...shown.map((m) => m.id)])])}
      >
        {t("Select all")}
      </button>
      <button
        type="button"
        onclick={() => {
          const ids = new Set(shown.map((m) => m.id));
          chosen = chosen.filter((id) => !ids.has(id));
        }}
      >
        {t("Clear")}
      </button>
    </div>
    <ul>
      {#each shown as m (m.id)}
        <li>
          <label>
            {#if taken.has(m.id)}
              <input type="checkbox" checked disabled />
            {:else}
              <input type="checkbox" value={m.id} bind:group={chosen} />
            {/if}
            <code>{m.id}</code>
            {#if taken.has(m.id)}<small class="detail">{t("already published")}</small>
            {:else if !m.chat}<small class="detail">{t("not a chat model")}</small>{/if}
          </label>
        </li>
      {/each}
    </ul>
    <button
      type="button"
      class="primary"
      disabled={busy || !free.length}
      onclick={(e) => publish(e.currentTarget.form!)}
    >
      {t("Publish selected")} · {free.length}
    </button>
    <small class="detail">
      {t("The team and the daily limit of this form apply to each model.")}
    </small>
  {/if}
</div>

<style>
  .publish {
    flex: 1 1 100%;
    grid-column: 1 / -1;
    min-width: 0;
  }
  .tools {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 10px 0;
  }
  .tools input {
    flex: 1 1 12rem;
    width: auto;
  }
  ul {
    list-style: none;
    margin: 0 0 10px;
    padding: 0;
    max-height: 20rem;
    overflow: auto;
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(100%, 17rem), 1fr));
    gap: 2px 12px;
  }
  li label {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 32px;
  }
  li input {
    flex: none;
    width: auto;
  }
  li code {
    overflow-wrap: anywhere;
  }
</style>
