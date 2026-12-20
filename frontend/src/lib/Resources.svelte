<script lang="ts">
  import { t } from "./i18n.svelte";
  import type { Snapshot } from "./api";
  import Icon from "./Icon.svelte";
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
    daily = $state(100);
  async function add(e: SubmitEvent) {
    e.preventDefault();
    const payload =
      kind === "providers"
        ? { name, base, protocol, secret }
        : kind === "models"
          ? { name, provider }
          : { name, daily };
    if (await save(kind, "POST", payload)) {
      name = "";
      secret = "";
      base = "";
    }
  }
</script>

{#if kind === "models" && !data.providers.length}
  <p class="empty">{t("Add a provider first to connect a model.")}</p>
{:else}
  <form class="inline" onsubmit={add}>
    <label>
      {kind === "keys"
        ? t("Team member")
        : kind === "models"
          ? t("Upstream model ID")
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
        />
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
    {:else}
      <label>
        {t("Requests per day")}<input
          required
          type="number"
          min="1"
          bind:value={daily}
        />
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
            {kind === "keys"
              ? t("Today / limit")
              : kind === "models"
                ? t("Provider")
                : t("Endpoint")}
          </th><th>{t("Status")}</th><th>{t("Actions")}</th>
        </tr>
      </thead>
      <tbody>
        {#each data[kind] as item (item.id)}
          <tr>
            <td>
              {item.name}{#if kind === "keys"}
                · {item.id}{/if}
            </td>
            <td>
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
              {:else if "base" in item}{item.protocol} · {item.base}
              {:else}{item.provider}{/if}
            </td>
            <td>
              {!item.enabled
                ? t("Disabled")
                : "available" in item && !item.available
                  ? t("Provider off")
                  : t("Enabled")}
            </td>
            <td>
              <div class="actions">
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
                    onclick={() => {
                      if (confirm(t("Remove") + " " + item.name + "?"))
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
