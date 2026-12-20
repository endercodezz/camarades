<script lang="ts">
  import type { Snapshot } from "./api";
  import { t } from "./i18n.svelte";
  let {
    data,
    save,
  }: {
    data: Snapshot;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  let name = $state(""),
    password = $state(""),
    team = $state(1),
    role = $state("user"),
    group = $state(""),
    daily = $state(1000);
</script>

<h2>{t("Teams")}</h2>
{#each data.teams as g (g.id)}
  <form
    class="day"
    onsubmit={(e) => {
      e.preventDefault();
      save("team/" + g.id, "PATCH", {
        daily: Number(new FormData(e.currentTarget).get("daily")),
      });
    }}
  >
    <b>{g.name}</b><progress max={g.daily} value={g.used}></progress>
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
  </label>
  <button>{t("Add team")}</button>
</form>
<h2>{t("Accounts")}</h2>
<form
  class="inline"
  onsubmit={async (e) => {
    e.preventDefault();
    if (await save("accounts", "POST", { name, password, team, role })) {
      password = "";
      name = "";
    }
  }}
>
  <label>
    {t("Username")}<input required autocomplete="off" bind:value={name} />
  </label>
  <label>
    {t("Password (12+ characters)")}<input
      type="password"
      minlength="12"
      required
      autocomplete="new-password"
      bind:value={password}
    />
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
  <button class="primary">{t("Create account")}</button>
</form>
<div class="scroll">
  <table>
    <thead>
      <tr>
        <th>{t("Username")}</th><th>{t("Team")}</th><th>{t("Role")}</th><th>
          {t("Actions")}
        </th>
      </tr>
    </thead>
    <tbody>
      {#each data.accounts as a}
        <tr>
          <td>{a.name}</td><td>
            {data.teams.find((g) => g.id === a.team)?.name}
          </td><td>{a.role === "user" ? t("User") : t("Administrator")}</td>
          <td>
            <button
              onclick={() =>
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
