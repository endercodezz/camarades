<script lang="ts">
  import { onDestroy } from "svelte";
  import { request, RequestError, type Listed } from "./api";
  import { t, message } from "./i18n.svelte";

  let {
    token,
    path,
    base,
    secret,
    consent,
    pick,
  }: {
    token: string;
    path: string;
    base?: string;
    secret?: string;
    consent?: boolean;
    pick?: (id: string) => void;
  } = $props();

  let models = $state<string[]>(),
    error = $state(""),
    busy = $state(false);
  const controller = new AbortController();
  onDestroy(() => controller.abort());

  async function check() {
    busy = true;
    models = undefined;
    error = "";
    try {
      const found = await request<(string | Listed)[]>(
        token,
        path,
        "POST",
        { base, secret, consent },
        controller.signal,
      );
      models = found.map((m) => (typeof m === "string" ? m : m.id));
    } catch (e) {
      error = e instanceof RequestError ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }
</script>

<button
  type="button"
  disabled={busy || base === "" || secret === "" || consent === false}
  onclick={check}
>
  {busy ? t("Checking…") : t("Check connection")}
</button>
<span role="status">
  {#if error}
    {message(error)}
  {:else if models}
    {t("Connected. Available models")} · {models.length}
  {/if}
</span>
{#if models?.length}
  <label>
    {pick ? t("Select a model") : t("Available models")}
    <select
      onchange={(event) => {
        const select = event.currentTarget;
        if (pick && select.value) {
          pick(select.value);
          select.value = "";
        }
      }}
    >
      <option value="" disabled selected>{t("Available models")}</option>
      {#each models as id}
        <option value={id}>{id}</option>
      {/each}
    </select>
  </label>
{/if}
