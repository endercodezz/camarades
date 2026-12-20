<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import { t } from "./i18n.svelte";
  import type { Snapshot } from "./api";
  import Icon from "./Icon.svelte";
  import { addedRows } from "./motion";
  const highlight = addedRows();
  let {
    data,
    kind,
    save,
  }: {
    data: Snapshot;
    kind: "providers" | "models" | "keys";
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  let name = $state(""),
    base = $state(""),
    protocol = $state("openai"),
    secret = $state(""),
    provider = $state<number>(),
    daily = $state(100),
    upstream = $state(""),
    team = $state(1),
    account = $state<number>();
  async function add(e: SubmitEvent) {
    e.preventDefault();
    const payload =
      kind === "providers"
        ? { name, base, protocol, secret }
        : kind === "models"
          ? { name, provider, team, upstream, daily }
          : { name, daily, account };
    if (await save(kind, "POST", payload)) {
      name = "";
      secret = "";
      base = "";
      upstream = "";
    }
  }
</script>

{#if kind === "models" && !data.providers.length}
  <p class="empty">{t("Add a provider first to connect a model.")}</p>
{:else if kind === "keys" && !data.accounts.length}
  <p>{t("Create accounts in Settings before issuing keys.")}</p>
{:else}
  <form class="inline" onsubmit={add}>
    <label>
      {kind === "keys"
        ? t("Key name")
        : kind === "models"
          ? t("Model name")
          : t("Provider name")}<input
        required
        bind:value={name}
        placeholder={kind === "keys"
          ? "Alex"
          : kind === "models"
            ? "gpt-4.1"
            : "OpenAI"}
      />
    </label>
    {#if kind === "providers"}
      <label>
        {t("Protocol")}<select bind:value={protocol}>
          <option value="openai">OpenAI</option><option value="anthropic">
            Anthropic
          </option>
        </select>
      </label>
      <label class="wide">
        {t("Base URL including version")}<input
          required
          type="url"
          bind:value={base}
          placeholder={protocol === "openai"
            ? "https://api.openai.com/v1"
            : "https://api.anthropic.com/v1"}
          pattern="[hH][tT][tT][pP][sS]://.+"
        />
        <span class="hint">
          {t("Use an authorized API key and its HTTPS endpoint.")}
        </span>
      </label>
      <label>
        {t("Provider API key")}<input
          required
          type="password"
          autocomplete="off"
          bind:value={secret}
        />
      </label>
    {:else if kind === "models"}
      <label>
        {t("Provider")}<select required bind:value={provider}>
          <option disabled value={undefined}>
            {t("Select provider")}
          </option>{#each data.providers as p}<option value={p.id}>
              {p.name}
            </option>{/each}
        </select>
      </label>
      <label>
        {t("Upstream ID (optional)")}<input bind:value={upstream} />
      </label>
      <label>
        {t("Team")}<select bind:value={team}>
          {#each data.teams as g}<option value={g.id}>{g.name}</option>{/each}
        </select>
      </label>
    {:else}
      <label>
        {t("Team member")}<select required bind:value={account}>
          <option value={undefined} disabled>
            {t("Select an account")}
          </option>{#each data.accounts.filter((a) => a.enabled) as a}<option
              value={a.id}
            >
              {a.name} · {data.teams.find((g) => g.id === a.team)?.name}
            </option>{/each}
        </select>
      </label>
    {/if}
    {#if kind !== "providers"}
      <label>
        {t("Requests per day")}<input
          required
          type="number"
          min="1"
          bind:value={daily}
        />
        <span class="hint">{t("Set a positive daily request limit")}</span>
      </label>
    {/if}
    <button class="primary">
      <Icon name="plus" size={17} />{kind === "keys"
        ? t("Issue key")
        : kind === "models"
          ? t("Add model")
          : t("Add provider")}
    </button>
  </form>
{/if}
{#if data[kind].length}
  <div class="scroll">
    <table>
      <thead>
        <tr>
          <th>{t("Name")}</th><th>
            {kind === "providers" ? t("Endpoint") : t("Today / limit")}
          </th><th>{t("Status")}</th><th>{t("Actions")}</th>
        </tr>
      </thead>
      <tbody>
        {#each data[kind] as item (item.id)}
          <tr {@attach highlight}>
            <td>
              {#if "upstream" in item}<code>
                  {item.name}
                </code>{:else}{item.name}{/if}{#if "team" in item}<br /><small
                  class="detail"
                >
                  {data.teams.find((g) => g.id === item.team)?.name} · {"account" in
                  item
                    ? data.accounts.find((a) => a.id === item.account)?.name
                    : item.provider}
                </small>{/if}{#if "owner" in item && item.owner}<br /><small
                  class="detail">{t("Offered by")} {item.owner}</small
                >{/if}{#if kind === "keys"}
                · {item.id}{/if}
            </td>
            <td
              data-label={"daily" in item ? t("Today / limit") : t("Endpoint")}
            >
              {#if "daily" in item}
                <form
                  class="limit"
                  onsubmit={(e) => {
                    e.preventDefault();
                    save(kind + "/" + item.id, "PATCH", {
                      daily: Number(new FormData(e.currentTarget).get("daily")),
                    });
                  }}
                >
                  {item.used} /
                  <input
                    aria-label={t("Daily limit for") + " " + item.name}
                    name="daily"
                    type="number"
                    min="1"
                    value={item.daily}
                    required
                  /><button>{t("Save")}</button>
                </form>
              {:else}{item.protocol} · <code>{item.base}</code>{/if}
            </td>
            <td>
              <span
                class={[
                  "status",
                  {
                    enabled:
                      item.enabled &&
                      (!("available" in item) || item.available),
                  },
                ]}
              >
                {"status" in item && item.status !== "approved"
                  ? item.status === "pending"
                    ? t("Awaiting approval")
                    : t("Rejected")
                  : !item.enabled
                  ? t("Disabled")
                  : "available" in item && !item.available
                    ? t("Provider off")
                    : t("Enabled")}
              </span>
            </td>
            <td>
              <div class="actions">
                {#if "status" in item && item.status === "pending"}
                  <button
                    class="primary"
                    onclick={async () => {
                      if (
                        await confirmAction(
                          t(
                            "Approve? Team requests to these models will be sent to",
                          ) +
                            " " +
                            item.base,
                        )
                      )
                        save("providers/" + item.id + "/approve", "POST");
                    }}
                  >
                    {t("Approve")}
                  </button>
                  <button
                    onclick={() =>
                      save("providers/" + item.id + "/reject", "POST")}
                  >
                    {t("Reject")}
                  </button>
                {/if}
                <button
                  onclick={() =>
                    save(kind + "/" + item.id, "PATCH", {
                      enabled: !item.enabled,
                    })}
                >
                  {item.enabled ? t("Disable") : t("Enable")}
                </button>
                {#if kind !== "keys"}<button
                    aria-label={t("Remove") + " " + item.name}
                    onclick={async () => {
                      if (
                        await confirmAction(t("Remove") + " " + item.name + "?")
                      )
                        save(kind + "/" + item.id, "DELETE");
                    }}
                  >
                    <Icon name="trash" size={16} />
                  </button>{/if}
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else}<p class="empty">
    {kind === "keys"
      ? t("No keys issued.")
      : kind === "models"
        ? t("No models configured.")
        : t("No providers configured.")}
  </p>{/if}
