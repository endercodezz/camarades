<script lang="ts">
  import { limitFrom, type Quota, type Snapshot } from "./api";
  import { confirmAction } from "./Confirmation.svelte";
  import { locale, t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import LimitField from "./LimitField.svelte";
  import Meter from "./Meter.svelte";

  let {
    team,
    data,
    save,
  }: {
    team: Snapshot["teams"][number];
    data: Snapshot;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();

  type Scope = "team" | "model" | "key";
  type Counter = Quota & { id: number; name: string };
  const path = $derived("team/" + team.id);
  const models = $derived(data.models.filter((m) => m.team === team.id));
  const keys = $derived(data.keys.filter((k) => k.team === team.id));
  const owners = $derived(new Map(data.accounts.map((a) => [a.id, a.name])));
  const number = (n: number) => n.toLocaleString(locale.code);

  function change(scope: Scope, id: number, form: HTMLFormElement) {
    const limit = limitFrom(form);
    if (scope === "team") return save(path, "PATCH", limit);
    return save(scope + "s/" + id, "PATCH", { team: team.id, ...limit });
  }
  function changeTokens(scope: Scope, id: number, form: HTMLFormElement) {
    const tokenLimit = limitFrom(form);
    if (scope === "team") return save(path, "PATCH", { tokenLimit });
    return save(scope + "s/" + id, "PATCH", { team: team.id, tokenLimit });
  }

  async function reset(scope: Scope, item: Counter) {
    const target =
      scope === "team"
        ? team.name
        : team.name +
          " / " +
          (scope === "model" ? t("Model") : t("Key")) +
          " · " +
          item.name +
          " #" +
          item.id;
    const question =
      t("Reset today’s usage") +
      " · " +
      target +
      "? " +
      t("Other counters and request history will stay unchanged.");
    if (await confirmAction(question))
      await save(path + "/reset", "POST", {
        scope,
        id: scope === "team" ? undefined : item.id,
        confirm: true,
      });
  }
</script>

{#snippet counter(scope: Scope, item: Counter, title: string, detail: string)}
  <div class="counter">
    <div class="description">
      <b>{title}</b>
      <small>{detail}</small>
    </div>
    <div class="usage">
      <div>
        {t("Requests")} · {number(item.used)} / {item.daily === null
          ? "∞ · " + t("No limit")
          : number(item.daily)}
      </div>
      {#if item.daily !== null}
        <Meter label={title} value={item.used} max={item.daily} />
      {/if}
      <small>{t("Resets at 00:00 UTC")}</small>
    </div>
    <form
      class="limit"
      onsubmit={(e) => {
        e.preventDefault();
        change(scope, item.id, e.currentTarget);
      }}
    >
      <LimitField
        label={t("Daily limit for") + " " + title}
        value={item.daily}
        hideLabel
      />
      <button>{t("Save")}</button>
    </form>
    <button
      class="reset"
      disabled={!item.used && !item.tokens}
      aria-label={t("Reset today’s usage") + " · " + title}
      onclick={() => reset(scope, item)}
    >
      <Icon name="refresh" size={15} />{t("Reset")}
    </button>
    <div class="usage">
      <div>
        {t("Tokens")} · {number(item.tokens)} / {item.tokenDaily === null
          ? "∞ · " + t("No limit")
          : number(item.tokenDaily)}
      </div>
      {#if item.tokenDaily !== null}
        <Meter
          label={t("Tokens") + " · " + title}
          value={item.tokens}
          max={item.tokenDaily}
        />
      {/if}
    </div>
    <form
      class="limit"
      onsubmit={(e) => {
        e.preventDefault();
        changeTokens(scope, item.id, e.currentTarget);
      }}
    >
      <LimitField
        label={t("Daily token limit for") + " " + title}
        value={item.tokenDaily}
        initial={1000000}
        max={1000000000000000}
        hideLabel
      />
      <button>{t("Save")}</button>
    </form>
  </div>
{/snippet}

<section class="box">
  <div class="box-title">
    <Icon name="team" size={16} /><b>{t("Team")}</b>
  </div>
  <form
    class="rename"
    onsubmit={(e) => {
      e.preventDefault();
      save(path, "PATCH", { name: new FormData(e.currentTarget).get("name") });
    }}
  >
    <label>
      {t("Team name")}
      <input name="name" required maxlength="160" value={team.name} />
    </label>
    <button>{t("Save")}</button>
  </form>
  {@render counter(
    "team",
    team,
    t("Team limit per day"),
    t("Shared by every member and key of the team."),
  )}
  <div class="counter default">
    <div class="description">
      <b>{t("Default for new keys")}</b>
      <small>
        {t(
          "You can change this limit when issuing a key. Existing keys keep their limits.",
        )}
      </small>
    </div>
    <form
      class="limit"
      onsubmit={(e) => {
        e.preventDefault();
        save(path, "PATCH", { defaultKeyLimit: limitFrom(e.currentTarget) });
      }}
    >
      <LimitField
        label={t("Default for new keys")}
        value={team.defaultKeyDaily}
        hideLabel
      />
      <button>{t("Save")}</button>
    </form>
  </div>
</section>
<section class="box">
  <div class="box-title">
    <Icon name="proxy" size={16} /><b>{t("Models")}</b><span class="badge">
      {models.length}
    </span>
  </div>
  {#each models as m (m.id)}
    {@render counter(
      "model",
      m,
      m.name,
      m.provider + (m.enabled ? "" : " · " + t("Disabled")),
    )}
  {:else}
    <p>{t("No models configured.")}</p>
  {/each}
</section>
<section class="box">
  <div class="box-title">
    <Icon name="key" size={16} /><b>{t("API Keys")}</b><span class="badge">
      {keys.length}
    </span>
  </div>
  {#each keys as k (k.id)}
    {@render counter(
      "key",
      k,
      k.name + " · #" + k.id,
      (owners.get(k.account) ?? team.name) +
        (k.enabled ? "" : " · " + t("Disabled")),
    )}
  {:else}
    <p>{t("No keys in this team.")}</p>
  {/each}
</section>

<style>
  section + section {
    margin-top: 16px;
  }
  .counter,
  .rename,
  p {
    padding: 14px 16px;
  }
  .rename {
    display: flex;
    align-items: end;
    flex-wrap: wrap;
    gap: 8px;
  }
  .rename label {
    display: grid;
    gap: 4px;
    flex: 0 1 24rem;
    min-width: 0;
  }
  .counter {
    display: grid;
    align-items: center;
    gap: 12px 24px;
    grid-template-columns: minmax(0, 1fr) minmax(10rem, 1fr) 24rem 7rem;
    overflow-wrap: anywhere;
  }
  .counter + .counter,
  .rename + .counter {
    border-top: var(--border);
  }
  .description,
  .usage {
    display: grid;
    gap: 4px;
  }
  .counter:not(.default) .description {
    grid-row: span 2;
  }
  .default .description {
    grid-column: span 2;
  }
  .limit {
    justify-content: space-between;
  }
  .limit :global(input[type="number"]) {
    width: 8rem;
  }
  .reset {
    color: var(--error);
  }
  @media (max-width: 1000px) {
    .counter {
      grid-template-columns: 1fr auto;
      gap: 12px;
    }
    .counter:not(.default) .description {
      grid-row: auto;
    }
    .usage {
      min-width: 10rem;
    }
    .limit {
      justify-content: start;
    }
    .reset {
      justify-self: end;
    }
  }
  @media (max-width: 540px) {
    .counter {
      grid-template-columns: minmax(0, 1fr);
    }
    .default .description {
      grid-column: auto;
    }
    .counter:not(.default) .limit {
      display: contents;
    }
    .counter:not(.default) {
      grid-template-columns: 1fr 1fr;
    }
    .description,
    .usage {
      grid-column: 1 / -1;
    }
    .counter:not(.default) .limit button {
      grid-column: 1;
    }
    .reset {
      justify-self: stretch;
    }
  }
</style>
