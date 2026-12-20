<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import type { Snapshot } from "./api";
  import { t } from "./i18n.svelte";
  import Meter from "./Meter.svelte";
  import { addedRows } from "./motion";
  const highlight = addedRows();
  let {
    data,
    save,
  }: {
    data: Snapshot;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  let name = $state(""),
    team = $state(1),
    role = $state("user"),
    group = $state(""),
    daily = $state(1000);
</script>

<h2>{t("Teams")}</h2>
{#each data.teams as g (g.id)}
  <form
    {@attach highlight}
    class="day"
    onsubmit={(e) => {
      e.preventDefault();
      save("team/" + g.id, "PATCH", {
        daily: Number(new FormData(e.currentTarget).get("daily")),
      });
    }}
  >
    <b>{g.name}</b><Meter label={g.name} max={g.daily} value={g.used} />
    <span>{g.used} /</span><input
      required
      type="number"
      name="daily"
      min="1"
      aria-label={t("Daily limit for") + " " + g.name}
      value={g.daily}
    /><button>{t("Save")}</button>
  </form>
{/each}
<form
  class="inline"
  onsubmit={async (e) => {
    e.preventDefault();
    if (await save("teams", "POST", { name: group, daily })) group = "";
  }}
>
  <label>{t("New team")}<input required bind:value={group} /></label>
  <label>
    {t("Requests per day")}<input
      type="number"
      min="1"
      required
      bind:value={daily}
    />
    <span class="hint">{t("Set a positive daily request limit")}</span>
  </label>
  <button>{t("Add team")}</button>
</form>
<h2>{t("Accounts")}</h2>
<form
  class="inline"
  onsubmit={async (e) => {
    e.preventDefault();
    if (await save("accounts", "POST", { name, team, role })) {
      role = "user";
      name = "";
    }
  }}
>
  <label>
    {t("Username")}<input required autocomplete="off" bind:value={name} />
  </label>

  <label>
    {t("Role")}<select bind:value={role}>
      <option value="user">{t("User")}</option><option value="admin">
        {t("Administrator")}
      </option>
    </select>
  </label>
  <label>
    {t("Team")}<select bind:value={team}>
      {#each data.teams as g}<option value={g.id}>{g.name}</option>{/each}
    </select>
  </label>
  <button class="primary">{t("Add user")}</button>
</form>
<div class="scroll">
  <table>
    <thead>
      <tr>
        <th>{t("Username")}</th><th>{t("Team")}</th><th>{t("Role")}</th><th>
          {t("Status")}
        </th><th>
          {t("Actions")}
        </th>
      </tr>
    </thead>
    <tbody>
      {#each data.accounts as a (a.id)}
        <tr {@attach highlight}>
          <td>{a.name}</td><td data-label={t("Team")}>
            {data.teams.find((g) => g.id === a.team)?.name}
          </td><td data-label={t("Role")}>
            {a.role === "user" ? t("User") : t("Administrator")}
          </td>
          <td>
            <span class={["status", { enabled: a.enabled }]}>
              {a.enabled ? t("Enabled") : t("Disabled")}
            </span>
          </td>
          <td>
            <button
              onclick={async () =>
                (await confirmAction(
                  (a.enabled ? t("Disable") : t("Enable")) + " " + a.name + "?",
                )) &&
                save("accounts/" + a.id, "PATCH", { enabled: !a.enabled })}
            >
              {a.enabled ? t("Disable") : t("Enable")}
            </button>
          </td>
        </tr>
      {/each}
    </tbody>
  </table>
</div>
