<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import { t } from "./i18n.svelte";
  import type { Snapshot } from "./api";
  import Icon from "./Icon.svelte";
  import ModelDiscovery from "./ModelDiscovery.svelte";
  import ProviderFields from "./ProviderFields.svelte";
  import { addedRows } from "./motion";
  import { formatDateTime } from "./format";
  import Fallbacks from "./Fallbacks.svelte";
  const highlight = addedRows();
  let {
    token,
    data,
    kind,
    save,
  }: {
    token: string;
    data: Snapshot;
    kind: "providers" | "models";
    save: (path: string, method: string, body?: object) => Promise<boolean>;
  } = $props();
  let name = $state(""),
    consent = $state(false),
    base = $state(""),
    protocol = $state("openai"),
    secret = $state(""),
    provider = $state<number>(),
    daily = $state(100),
    upstream = $state(""),
    team = $state(1);
  const selected = $derived(data.providers.find((p) => p.id === provider));
  async function add(e: SubmitEvent) {
    e.preventDefault();
    const payload =
      kind === "providers"
        ? { name, base, protocol, secret, consent }
        : { name, provider, team, upstream, daily };
    if (await save(kind, "POST", payload)) {
      name = "";
      secret = "";
      base = "";
      consent = false;
      upstream = "";
    }
  }
</script>

{#if kind === "models" && !data.providers.length}
  <p class="empty">{t("Add a provider first to connect a model.")}</p>
{:else}
  <form class="inline" onsubmit={add}>
    {#if kind === "providers"}
      <ProviderFields {token} bind:name bind:consent bind:protocol bind:base bind:secret />
    {:else if kind === "models"}
      <label>
        {t("Model name")}<input required bind:value={name} placeholder="gpt-4.1" />
      </label>
      <label>
        {t("Provider")}<select
          required
          bind:value={provider}
          onchange={() => (upstream = "")}
        >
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
      {#if selected?.protocol === "openai" && selected.enabled && selected.status === "approved" && !selected.owner}
        {#key provider}
          <ModelDiscovery
            {token}
            path={"providers/" + provider + "/models"}
            pick={(id) => {
              upstream = id;
              if (!name) name = id;
            }}
          />
        {/key}
      {/if}
      <label>
        {t("Team")}<select bind:value={team}>
          {#each data.teams as g}<option value={g.id}>{g.name}</option>{/each}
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
    <button class="primary" disabled={kind === "providers" && !consent}>
      <Icon name="plus" size={17} />{kind === "models"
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
                  {data.teams.find((g) => g.id === item.team)?.name} · {item.provider}
                </small>{/if}{#if "fallbacks" in item && ["openai", "anthropic"].includes(data.providers.find((p) => p.id === item.providerId)?.protocol ?? "")}<Fallbacks
                  model={item}
                  providers={data.providers}
                  {save}
                />{/if}{#if "owner" in item && item.owner}<br /><small
                  class="detail">{t("Offered by")} {item.owner}</small
                >{/if}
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
                      team: item.team,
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
                    : "paused" in item && item.paused
                      ? t("Paused until") + " " + formatDateTime(item.paused)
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
                <button
                    aria-label={t("Remove") + " " + item.name}
                    onclick={async () => {
                      if (
                        await confirmAction(t("Remove") + " " + item.name + "?")
                      )
                        save(kind + "/" + item.id, "DELETE");
                    }}
                  >
                    <Icon name="trash" size={16} />
                  </button>
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </div>
{:else}<p class="empty">
    {kind === "models"
      ? t("No models configured. Publish one so the team can call it by name.")
      : t("No providers configured. Connect one with its API key, or approve a member’s offer.")}
  </p>{/if}
