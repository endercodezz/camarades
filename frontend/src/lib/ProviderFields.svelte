<script lang="ts">
  import ModelDiscovery from "./ModelDiscovery.svelte";
  import { t } from "./i18n.svelte";
  // Provider endpoint fields shared by the administrator and member offer forms.
  let {
    token,
    pick,
    resetModels,
    name = $bindable(""),
    consent = $bindable(false),
    protocol = $bindable("openai"),
    base = $bindable(""),
    secret = $bindable(""),
  }: {
    token: string;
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
    {
      name: "Gemini",
      base: "https://generativelanguage.googleapis.com/v1beta/openai",
    },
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
    protocol = value === "anthropic" ? value : "openai";
    secret = "";
    consent = false;
    resetModels?.();
  }
</script>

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
<label>
  {t("Provider name")}<input
    required
    maxlength="160"
    bind:value={name}
    placeholder="OpenAI"
  />
</label>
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
<label>
  {t("Provider API key")}<input
    required
    type="password"
    autocomplete="off"
    maxlength="4096"
    bind:value={secret}
    oninput={() => (consent = false)}
  />
</label>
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
