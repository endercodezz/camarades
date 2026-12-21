<script lang="ts">
  import ModelDiscovery from "./ModelDiscovery.svelte";
  import { t } from "./i18n.svelte";
  // Provider endpoint fields shared by the administrator and member offer forms.
  let {
    token,
    pick,
    protocol = $bindable("openai"),
    base = $bindable(""),
    secret = $bindable(""),
  }: {
    token: string;
    pick?: (id: string) => void;
    protocol: string;
    base: string;
    secret: string;
  } = $props();
</script>

<label>
  {t("Protocol")}<select bind:value={protocol}>
    <option value="openai">{t("OpenAI-compatible")}</option>
    <option value="anthropic">Anthropic</option>
  </select>
</label>
<label class="wide">
  {t("Base URL including version")}<input
    required
    type="url"
    maxlength="512"
    bind:value={base}
    placeholder={protocol === "openai"
      ? "https://host/v1"
      : "https://api.anthropic.com/v1"}
    pattern="[hH][tT][tT][pP][sS]://.+"
  />
  <span class="hint">
    {#if protocol === "openai"}https://host/v1 ·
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
  />
</label>
{#if protocol === "openai"}
  {#key base}
    {#key secret}
      <ModelDiscovery
        {token}
        {base}
        {secret}
        {pick}
        path={pick ? "/me/providers/check" : "providers/check"}
      />
    {/key}
  {/key}
{/if}
