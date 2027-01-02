<script module lang="ts">
  export const geminiBase =
    "https://generativelanguage.googleapis.com/v1beta/openai";
</script>

<script lang="ts">
  import ModelDiscovery from "./ModelDiscovery.svelte";
  import { t } from "./i18n.svelte";
  // Provider endpoint fields shared by the administrator and member offer forms.
  let {
    token,
    google = false,
    pick,
    resetModels,
    name = $bindable(""),
    consent = $bindable(false),
    protocol = $bindable("openai"),
    base = $bindable(""),
    secret = $bindable(""),
  }: {
    token: string;
    google?: boolean;
    pick?: (id: string) => void;
    resetModels?: () => void;
    name: string;
    consent: boolean;
    protocol: string;
    base: string;
    secret: string;
  } = $props();
  const presets = [
    { name: "Mistral", base: "https://api.mistral.ai/v1" },
    { name: "DeepSeek", base: "https://api.deepseek.com" },
    { name: "Muse", base: "https://api.meta.ai/v1" },
    {
      name: "Gemini",
      base: geminiBase,
    },
    // One OpenCode Console key serves every API below the plan's base URL.
    { name: "OpenCode Go", base: "https://opencode.ai/inference/go" },
    { name: "OpenCode Zen", base: "https://opencode.ai/inference" },
  ];
  let choice = $state("");
  const preset = $derived(
    presets.find((p) => p.name === choice && p.base === base),
  );

  function choose(value: string) {
    choice = value;
    const next = presets.find((p) => p.name === value);
    name = next?.name ?? "";
    base = next?.base ?? "";
    protocol =
      value === "anthropic"
        ? value
        : value.startsWith("OpenCode")
          ? "opencode"
          : "openai";
    secret = "";
    consent = false;
    resetModels?.();
  }
</script>

{#if !google}
  <label>
    {t("Protocol")}<select
      value={preset ? preset.name : protocol}
      onchange={(event) => choose(event.currentTarget.value)}
    >
      <option value="openai">{t("OpenAI-compatible")}</option>
      {#each presets as p}
        <option value={p.name}>
          {p.name === "Gemini" ? t("Gemini (API key)") : p.name}
        </option>
      {/each}
      <option value="anthropic">Anthropic</option>
    </select>
  </label>
{/if}
<label>
  {t("Provider name")}<input
    required
    maxlength="160"
    bind:value={name}
    placeholder="OpenAI"
  />
</label>
{#if !google}
  <label class="wide">
    {t("Base URL including version")}<input
      required
      type="url"
      maxlength="512"
      bind:value={base}
      readonly={!!preset}
      oninput={() => {
        choice = "";
        consent = false;
      }}
      placeholder={protocol === "openai"
        ? "https://host/v1"
        : "https://api.anthropic.com/v1"}
      pattern="[hH][tT][tT][pP][sS]://.+"
    />
    <span class="hint">
      {#if protocol === "openai" && !preset}https://host/v1 ·
      {/if}
      {t("Use an authorized API key and its HTTPS endpoint.")}
    </span>
  </label>
{/if}
<label>
  {google ? "GEMINI_API_KEY" : t("Provider API key")}<input
    required
    type="password"
    autocomplete="off"
    maxlength="4096"
    bind:value={secret}
    oninput={() => (consent = false)}
  />
</label>
{#if protocol === "opencode"}
  <p class="notice warning" role="note">
    {t(
      "OpenCode Go is meant for coding agents and its traffic is monitored. Sharing a subscription or sending other kinds of requests may get the account limited or blocked. You connect it at your own risk.",
    )}
    {t("Each OpenCode key is one account. Add several to switch on a limit.")}
  </p>
{/if}
<label class="consent">
  <input type="checkbox" required bind:checked={consent} />
  {t(
    "I accept the risk of a provider ban and agree to pay for team requests using this key.",
  )}
</label>
{#if protocol === "openai"}
  {#key base}
    {#key secret}
      <ModelDiscovery
        {token}
        {base}
        {secret}
        {consent}
        {pick}
        path={pick ? "/me/providers/check" : "providers/check"}
      />
    {/key}
  {/key}
{/if}

<style>
  .warning {
    flex-basis: 100%;
    margin: 0;
    padding-left: 12px;
    border-left: 3px solid #d29922;
  }
</style>
