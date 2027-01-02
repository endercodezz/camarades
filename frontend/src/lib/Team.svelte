<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import { limitFrom, type Snapshot } from "./api";
  import { locale, t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import QuotaRow from "./QuotaRow.svelte";
  import TeamLimits from "./TeamLimits.svelte";
  import KeyModels from "./KeyModels.svelte";
  import LimitField from "./LimitField.svelte";
  import { addedRows } from "./motion";
  // Everything an administrator does with people: teams, members, their roles,
  // sign-in state and personal keys.
  const highlight = addedRows();
  let {
    data,
    save,
  }: {
    data: Snapshot;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  let selected = $state(1),
    limits = $state(false),
    query = $state(""),
    issuing = $state<number>(),
    keyName = $state(""),
    keyModels = $state<number[] | null>(null),
    // The key whose model list is being edited, with the draft.
    access = $state<{ key: number; models: number[] | null }>(),
    member = $state(""),
    role = $state("user"),
    group = $state("");
  const team = $derived(
    data.teams.find((g) => g.id === selected) ?? data.teams[0],
  );
  const inTeam = $derived(data.accounts.filter((a) => a.team === team?.id));
  const members = $derived(
    inTeam.filter((a) =>
      a.name.toLowerCase().includes(query.trim().toLowerCase()),
    ),
  );
  const models = $derived(data.models.filter((m) => m.team === team?.id));
  const keysOf = (id: number) => data.keys.filter((k) => k.account === id);
  type Account = Snapshot["accounts"][number];

  // A select only changes after confirmation; otherwise it returns to the saved value.
  async function choose(
    e: Event & { currentTarget: HTMLSelectElement },
    question: string,
    path: string,
    body: object,
    saved: string,
  ) {
    const field = e.currentTarget;
    if (!(await confirmAction(question)) || !(await save(path, "PATCH", body)))
      field.value = saved;
  }
  async function act(
    question: string,
    path: string,
    method: string,
    body?: object,
  ) {
    if (await confirmAction(question)) await save(path, method, body);
  }
  function startKey(a: Account) {
    issuing = a.id;
    keyName = a.name;
    keyModels = null;
  }
</script>

<div class="team-switch inline">
  <label>
    {t("Team")}<select
      bind:value={selected}
      onchange={() => {
        query = "";
        issuing = undefined;
      }}
    >
      {#each data.teams as g (g.id)}<option value={g.id}>
          {g.name} · {data.accounts.filter((a) => a.team === g.id).length}
        </option>{/each}
    </select>
  </label>
  <div class="views">
    <button aria-pressed={!limits} onclick={() => (limits = false)}>
      <Icon name="team" size={16} />{t("Members")}
    </button>
    <button aria-pressed={limits} onclick={() => (limits = true)}>
      <Icon name="usage" size={16} />{t("Limits")}
    </button>
  </div>
  <details class="new-team">
    <summary>{t("New team")}</summary>
    <form
      class="inline"
      onsubmit={async (e) => {
        e.preventDefault();
        const form = e.currentTarget;
        if (await save("teams", "POST", { name: group, ...limitFrom(form) }))
          group = "";
      }}
    >
      <label>
        {t("Name")}<input required maxlength="160" bind:value={group} />
      </label>
      <LimitField value={1000} label={t("Requests per day")} />
      <button>{t("Add team")}</button>
    </form>
  </details>
</div>

{#if team && limits}
  {#key team.id}
    <TeamLimits {team} {data} {save} />
  {/key}
{:else if team}
  <section class="box quotas">
    <div class="box-title">
      <Icon name="team" size={16} /><b>{team.name}</b>
      <span class="badge">{inTeam.length}</span>
    </div>
    <QuotaRow
      name={t("Team requests today")}
      used={team.used}
      daily={team.daily}
      tokens={team.tokens}
      tokenDaily={team.tokenDaily}
      icon="usage"
    />
  </section>

  <h2>{t("Members")}</h2>
  <form
    class="inline"
    onsubmit={async (e) => {
      e.preventDefault();
      if (
        await save("accounts", "POST", { name: member, team: team.id, role })
      ) {
        member = "";
        role = "user";
      }
    }}
  >
    <label>
      {t("Username")}<input
        required
        autocomplete="off"
        maxlength="160"
        bind:value={member}
      />
      <span class="hint">
        {t("The new member gets a one-time random password.")}
      </span>
    </label>
    <label>
      {t("Role")}<select bind:value={role}>
        <option value="user">{t("User")}</option>
        <option value="admin">{t("Administrator")}</option>
      </select>
    </label>
    <button class="primary">
      <Icon name="plus" size={16} />{t("Add user")}
    </button>
  </form>
  {#if inTeam.length > 4}
    <label class="search">
      {t("Search by name")}<input type="search" bind:value={query} />
    </label>
  {/if}

  {#each members as a (a.id)}
    <article class="box member" {@attach highlight}>
      <div class="box-title">
        <b>{a.name}</b>
        <span class="badge">
          {a.role === "admin" ? t("Administrator") : t("User")}
        </span>
        <span class={["status", { enabled: a.enabled }]}>
          {a.enabled ? t("Enabled") : t("Disabled")}
        </span>
        {#if a.twoFactor}<span class="badge">2FA</span>{/if}
        {#if a.blockedUntil}
          <span class="badge warn">
            {t("Sign-in blocked until")}&nbsp;<time datetime={a.blockedUntil}>
              {new Date(a.blockedUntil).toLocaleTimeString(locale.code, {
                hour12: false,
              })}
            </time>
          </span>
        {/if}
        <small class="detail">{t("Active sessions")} · {a.sessions}</small>
      </div>
      {#each keysOf(a.id) as k (k.id)}
        <div class={["key", { off: !k.enabled }]}>
          <QuotaRow
            name={k.name}
            used={k.used}
            daily={k.daily}
            tokens={k.tokens}
            tokenDaily={k.tokenDaily}
            icon="key"
            id={k.id}
          />
          <form
            class="row-form limit"
            onsubmit={(e) => {
              e.preventDefault();
              save("keys/" + k.id, "PATCH", {
                team: team.id,
                ...limitFrom(e.currentTarget),
              });
            }}
          >
            <LimitField
              value={k.daily}
              label={t("Daily limit for") + " " + k.name}
              hideLabel
            /><button>{t("Save")}</button>
            <button
              type="button"
              onclick={() =>
                act(
                  (k.enabled ? t("Disable") : t("Enable")) +
                    " · " +
                    k.name +
                    " #" +
                    k.id +
                    "?",
                  "keys/" + k.id,
                  "PATCH",
                  { team: team.id, enabled: !k.enabled },
                )}
            >
              {k.enabled ? t("Disable") : t("Enable")}
            </button>
            <button
              type="button"
              aria-expanded={access?.key === k.id}
              onclick={() =>
                (access =
                  access?.key === k.id
                    ? undefined
                    : { key: k.id, models: k.models && [...k.models] })}
            >
              {t("Models")} · {k.models ? k.models.length : t("all")}
            </button>
          </form>
          {#if access?.key === k.id}
            <form
              class="row-form access"
              onsubmit={async (e) => {
                e.preventDefault();
                const chosen = access?.models;
                if (
                  await save(
                    "keys/" + k.id,
                    "PATCH",
                    chosen ? { models: chosen } : { allModels: true },
                  )
                )
                  access = undefined;
              }}
            >
              <KeyModels {models} bind:value={access.models} />
              <button class="primary" disabled={access.models?.length === 0}>
                {t("Save")}
              </button>
              <button type="button" onclick={() => (access = undefined)}>
                {t("Cancel")}
              </button>
            </form>
          {/if}
        </div>
      {:else}
        <p class="note">
          {t("No keys yet. Issue one so the member can call the API.")}
        </p>
      {/each}
      {#if issuing === a.id}
        <form
          class="row-form issue"
          onsubmit={async (e) => {
            e.preventDefault();
            if (
              await save("keys", "POST", {
                name: keyName,
                account: a.id,
                team: team.id,
                models: keyModels ?? undefined,
                ...limitFrom(e.currentTarget),
              })
            )
              issuing = undefined;
          }}
        >
          <label>
            {t("Key name")}<input
              required
              maxlength="160"
              bind:value={keyName}
            />
          </label>
          <LimitField
            value={team.defaultKeyDaily}
            label={t("Requests per day")}
          />
          {#if models.length > 1}
            <KeyModels {models} bind:value={keyModels} />
          {/if}
          <button class="primary" disabled={keyModels?.length === 0}>
            {t("Issue key")}
          </button>
          <button type="button" onclick={() => (issuing = undefined)}>
            {t("Cancel")}
          </button>
        </form>
      {/if}
      <div class="actions">
        {#if issuing !== a.id && a.enabled}
          <button onclick={() => startKey(a)}>
            <Icon name="key" size={16} />{t("Issue key")}
          </button>
        {/if}
        <label>
          {t("Role")}<select
            value={a.role}
            onchange={(e) =>
              choose(
                e,
                t("Change role") + " · " + a.name + "?",
                "accounts/" + a.id,
                { role: e.currentTarget.value },
                a.role,
              )}
          >
            <option value="user">{t("User")}</option>
            <option value="admin">{t("Administrator")}</option>
          </select>
        </label>
        {#if data.teams.length > 1}
          <label>
            {t("Move to team")}<select
              value={String(a.team)}
              onchange={(e) =>
                choose(
                  e,
                  t("Move to team") +
                    " · " +
                    a.name +
                    " → " +
                    data.teams.find(
                      (g) => String(g.id) === e.currentTarget.value,
                    )?.name +
                    "? " +
                    t(
                      "Their keys move too. Resources they shared stop serving the old team.",
                    ),
                  "accounts/" + a.id,
                  { team: Number(e.currentTarget.value) },
                  String(a.team),
                )}
            >
              {#each data.teams as g (g.id)}<option value={String(g.id)}>
                  {g.name}
                </option>{/each}
            </select>
          </label>
        {/if}
        <button
          onclick={() =>
            act(
              t("Reset password") +
                " · " +
                a.name +
                "? " +
                t("You’ll see the new password once."),
              "accounts/" + a.id,
              "PATCH",
              { reset: true },
            )}
        >
          {t("Reset password")}
        </button>
        {#if a.blockedUntil}
          <button
            onclick={() =>
              act(
                t("Unlock sign-in") + " · " + a.name + "?",
                "accounts/" + a.id + "/unlock",
                "POST",
              )}
          >
            {t("Unlock sign-in")}
          </button>
        {/if}
        {#if a.sessions > 0}
          <button
            onclick={() =>
              act(
                t("Sign out everywhere") + " · " + a.name + "?",
                "accounts/" + a.id + "/sessions",
                "DELETE",
              )}
          >
            {t("Sign out everywhere")}
          </button>
        {/if}
        <button
          class={{ danger: a.enabled }}
          onclick={() =>
            act(
              (a.enabled ? t("Disable") : t("Enable")) + " · " + a.name + "?",
              "accounts/" + a.id,
              "PATCH",
              { enabled: !a.enabled },
            )}
        >
          {a.enabled ? t("Disable") : t("Enable")}
        </button>
      </div>
    </article>
  {:else}
    <p class="empty">
      {query
        ? t("No members match the search.")
        : t(
            "No members in this team yet. Add one above: they sign in with a one-time password and get personal keys here.",
          )}
    </p>
  {/each}
{/if}

<style>
  .team-switch {
    flex-direction: row;
    gap: 12px;
    align-items: end;
  }
  .team-switch > label {
    flex: 1 1 11rem;
  }
  .views {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  .views [aria-pressed="true"] {
    background: var(--selected);
    color: var(--accent);
    border-color: var(--accent);
  }
  .new-team {
    border: 0;
    padding: 0;
    margin: 0;
  }
  .new-team[open] {
    flex-basis: 100%;
  }
  .new-team summary {
    cursor: pointer;
    padding: 5px 10px;
    border-radius: var(--radius);
    background: var(--rail);
    border: var(--border);
  }
  .member {
    margin-top: 12px;
  }
  .member .box-title {
    flex-wrap: wrap;
  }
  .key {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding-right: 16px;
  }
  .key :global(.quota) {
    flex: 1 1 18rem;
  }
  .key > .row-form {
    padding-left: 16px;
  }
  .key.off {
    opacity: 0.6;
  }
  .key > .access {
    flex-basis: 100%;
    padding-bottom: 12px;
  }
  .row-form :global(.key-models) {
    flex: 1 1 100%;
  }
  .limit :global(input[type="number"]) {
    width: 7rem;
  }
  .row-form {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 8px;
  }
  .row-form label {
    flex: 1 1 152px;
  }
  .issue,
  .note,
  .actions {
    padding: 12px 16px;
  }
  .issue,
  .actions {
    border-top: var(--border);
  }
  .note {
    margin: 0;
    color: var(--muted);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 8px;
  }
  .actions label {
    display: grid;
    gap: 4px;
  }
  .search {
    display: grid;
    gap: 4px;
    max-width: 20rem;
    margin-top: 12px;
  }
  .warn {
    color: var(--error);
  }
</style>
