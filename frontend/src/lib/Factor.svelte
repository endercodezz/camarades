<script lang="ts">
  import { request } from "./api";
  import { message, t } from "./i18n.svelte";
  let {
    token,
    enabled = $bindable(),
    busy = $bindable(),
  }: { token: string; enabled: boolean; busy: boolean } = $props();
  let secret = $state(""),
    codes = $state<string[]>([]),
    error = $state("");
  async function update(form?: HTMLFormElement) {
    if (busy) return;
    busy = true;
    error = "";
    try {
      if (!form) {
        const result = await request<{ secret: string }>(
          token,
          "/auth/totp/setup",
          "POST",
        );
        secret = result.secret;
        return;
      }
      const result = await request<{ codes: string[] | null }>(
        token,
        "/auth/totp/" + (enabled ? "disable" : "enable"),
        "POST",
        Object.fromEntries(new FormData(form)),
      );
      form.reset();
      codes = result.codes ?? [];
      secret = "";
      enabled = !enabled;
    } catch (e) {
      error = message(e instanceof Error ? e.message : "Network");
    } finally {
      busy = false;
    }
  }
</script>

<details>
  <summary>
    {t("Two-factor authentication")} · {enabled ? t("Enabled") : t("Disabled")}
  </summary>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if codes.length}
    <section class="secret">
      <strong>
        {t("Save these single-use backup codes now. They appear once.")}
      </strong>
      {#each codes as code}<code>{code}</code>{/each}
      <button onclick={() => (codes = [])}>{t("Dismiss")}</button>
    </section>
  {:else if !enabled && !secret}
    <button disabled={busy} onclick={() => update()}>
      {t("Set up authenticator")}
    </button>
  {:else}
    {#if secret}
      <p>
        {t(
          "Enter this key in your authenticator within 10 minutes (TOTP, SHA-1, 6 digits, 30 seconds).",
        )}
      </p>
      <code>{secret}</code>
      <button
        disabled={busy}
        onclick={() => {
          secret = "";
          error = "";
        }}
      >
        {t("Cancel")}
      </button>
    {/if}
    <p>{t("Other sessions will be signed out. Use a fresh code.")}</p>
    <form
      class="inline"
      onsubmit={(e) => {
        e.preventDefault();
        update(e.currentTarget);
      }}
    >
      <label>
        {t("Current password")}<input
          type="password"
          name="password"
          autocomplete="current-password"
          required
        />
      </label>
      <label>
        {enabled
          ? t("Authenticator or backup code")
          : t("Authenticator code")}<input
          name="code"
          autocomplete="one-time-code"
          required
        />
      </label>
      <button disabled={busy} class="primary">
        {enabled ? t("Disable") : t("Enable")}
      </button>
    </form>
  {/if}
</details>
