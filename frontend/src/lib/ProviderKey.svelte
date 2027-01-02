<script lang="ts">
  import { untrack } from "svelte";
  import ProviderFields, { geminiBase } from "./ProviderFields.svelte";
  import { t } from "./i18n.svelte";
  let {
    token,
    save,
    member,
    google = false,
  }: {
    token: string;
    save: (path: string, method: string, body: object) => Promise<boolean>;
    member: boolean;
    google?: boolean;
  } = $props();
  let keyConsent = $state(false),
    name = $state(untrack(() => (google ? "Gemini" : ""))),
    protocol = $state("openai"),
    base = $state(untrack(() => (google ? geminiBase : ""))),
    secret = $state(""),
    modelIDs = $state(""),
    saving = $state(false);

  function pick(id: string) {
    const ids = modelIDs.split(/[\s,]+/).filter(Boolean);
    if (!ids.includes(id)) modelIDs = [...ids, id].join(", ");
  }

  async function offer(event: SubmitEvent) {
    event.preventDefault();
    if (!keyConsent || saving) return;
    saving = true;
    try {
      const models = modelIDs.split(/[\s,]+/).filter(Boolean);
      if (
        await save(member ? "/me/providers" : "providers", "POST", {
          name,
          base,
          protocol,
          secret,
          consent: keyConsent,
          ...(member ? { models } : {}),
        })
      ) {
        name = google ? "Gemini" : "";
        base = google ? geminiBase : "";
        protocol = "openai";
        secret = modelIDs = "";
        keyConsent = false;
      }
    } finally {
      saving = false;
    }
  }
</script>

<form class="inline offer" onsubmit={offer}>
  <ProviderFields
    {token}
    {google}
    pick={member ? pick : undefined}
    resetModels={() => (modelIDs = "")}
    bind:name
    bind:consent={keyConsent}
    bind:protocol
    bind:base
    bind:secret
  />
  {#if member}<label>
      {t("Model IDs, comma-separated")}<input
        name="models"
        bind:value={modelIDs}
        required
        placeholder={base === geminiBase
          ? "gemini-2.5-flash"
          : "gpt-5, gpt-5-mini"}
      />
    </label>{/if}
  <button class="primary" disabled={!keyConsent || saving}>
    {member ? t("Offer key") : t("Add provider")}
  </button>
</form>
