<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import type { Snapshot } from "./api";
  import { locale, t } from "./i18n.svelte";
  let {
    data,
    save,
  }: {
    data: Snapshot;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  const labels = {
    accounts: "Accounts",
    keys: "API Keys",
    models: "Models",
    providers: "Providers",
    teams: "Teams",
  } as const;
  let kind = $state<keyof typeof labels>("accounts"),
    filter = $state("");
  const rows = $derived(
    data[kind].filter((x) =>
      x.name.toLowerCase().includes(filter.trim().toLowerCase()),
    ),
  );
  function target(row: { id: number; name: string }) {
    return t(labels[kind]) + " #" + row.id + " · " + row.name + "?";
  }
  function action(enabled: boolean) {
    return enabled ? t("Disable") : t("Enable");
  }
</script>

<div class="inline">
  <label>
    {t("Records")}<select bind:value={kind} onchange={() => (filter = "")}>
      {#each Object.entries(labels) as [key, title]}<option value={key}>
          {t(title)} · {data[key as keyof typeof labels].length}
        </option>{/each}
    </select>
  </label>
  <label>
    {t("Search by name")}<input type="search" bind:value={filter} />
  </label>
</div>
<div class="scroll">
  <table>
    <thead>
      <tr>
        <th>ID</th><th>{t("Name")}</th><th>{t("Team")}</th><th>
          {t("Status")}
        </th><th>{t("Actions")}</th>
      </tr>
    </thead>
    <tbody>
      {#each rows as row (kind + row.id)}
        <tr>
          <td data-label="ID"><code>{row.id}</code></td><td
            data-label={t("Name")}
          >
            {row.name}
            {#if "role" in row}
              <div>{row.role === "admin" ? t("Administrator") : t("User")}</div>
            {/if}
          </td>
          <td data-label={t("Team")}>
            {"team" in row
              ? data.teams.find((x) => x.id === row.team)?.name
              : "—"}
          </td>
          <td>
            {#if "enabled" in row}
              <span class={["status", { enabled: row.enabled }]}>
                {row.enabled ? t("Enabled") : t("Disabled")}
              </span>
              {#if "sessions" in row}
                <div>2FA · {row.twoFactor ? t("Enabled") : t("Disabled")}</div>
                <div>{t("Active sessions")} · {row.sessions}</div>
                {#if row.blockedUntil}
                  <div>
                    {t("Sign-in blocked until")}
                    <time datetime={row.blockedUntil}>
                      {new Date(row.blockedUntil).toLocaleString(locale.code)}
                    </time>
                  </div>
                {/if}
              {/if}
            {:else}
              {row.used} / {row.daily}
            {/if}
          </td>
          <td>
            {#if "enabled" in row}
              <button
                onclick={async () => {
                  if (
                    await confirmAction(
                      action(row.enabled) + " · " + target(row),
                    )
                  )
                    save(kind + "/" + row.id, "PATCH", {
                      enabled: !row.enabled,
                    });
                }}
              >
                {action(row.enabled)}
              </button>
              {#if "sessions" in row}
                {#if row.blockedUntil}
                  <button
                    onclick={async () => {
                      if (await confirmAction(t("Unlock sign-in") + " · " + target(row)))
                        await save("accounts/" + row.id + "/unlock", "POST");
                    }}
                  >
                    {t("Unlock sign-in")}
                  </button>
                {/if}
                {#if row.sessions > 0}
                  <button
                    onclick={async () => {
                      if (await confirmAction(t("Sign out everywhere") + " · " + target(row)))
                        await save("accounts/" + row.id + "/sessions", "DELETE");
                    }}
                  >
                    {t("Sign out everywhere")}
                  </button>
                {/if}
              {/if}
              {#if kind === "models" || kind === "providers"}
                <button
                  onclick={async () => {
                    if (
                      await confirmAction(
                        t("Remove permanently") + " · " + target(row),
                      )
                    )
                      save(kind + "/" + row.id, "DELETE");
                  }}
                >
                  {t("Remove")}
                </button>
              {/if}
            {:else}
              <form
                class="inline"
                onsubmit={async (e) => {
                  e.preventDefault();
                  const daily = Number(
                    new FormData(e.currentTarget).get("daily"),
                  );
                  if (
                    await confirmAction(
                      t("Requests per day") +
                        " → " +
                        daily +
                        " · " +
                        target(row),
                    )
                  )
                    save("team/" + row.id, "PATCH", { daily });
                }}
              >
                <input
                  name="daily"
                  type="number"
                  aria-label={t("Daily limit for") + " " + row.name}
                  min="1"
                  required
                  value={row.daily}
                />
                <button>{t("Save")}</button>
              </form>
            {/if}
          </td>
        </tr>
      {:else}<tr><td colspan="5">{t("No records")}</td></tr>
      {/each}
    </tbody>
  </table>
</div>
