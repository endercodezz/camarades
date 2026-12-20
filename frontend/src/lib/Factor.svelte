<script lang="ts">
  import { onDestroy, onMount } from "svelte";
  import { appear } from "./motion";
  import { request } from "./api";
  import { message, t } from "./i18n.svelte";
  let {
    token,
    visible,
    enabled = $bindable(),
    busy = $bindable(),
    expanded = false,
  }: {
    token: string;
    visible: boolean;
    enabled: boolean;
    busy: boolean;
    expanded?: boolean;
  } = $props();
  let open = $state(false);
  onMount(() => {
    open = expanded;
  });
  const session = new AbortController();
  onDestroy(() => session.abort());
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
          undefined,
          session.signal,
        );
        if (session.signal.aborted) return;
        secret = result.secret;
        return;
      }
      const result = await request<{ codes: string[] | null }>(
        token,
        "/auth/totp/" + (enabled ? "disable" : "enable"),
        "POST",
        Object.fromEntries(new FormData(form)),
        session.signal,
      );
      if (session.signal.aborted) return;
      form.reset();
      codes = result.codes ?? [];
      secret = "";
      enabled = !enabled;
    } catch (e) {
      error = e instanceof Error ? e.message : "Network";
    } finally {
      if (!session.signal.aborted) busy = false;
    }
  }
</script>

<details bind:open>
  <summary>
    {t("Two-factor authentication")} · {enabled ? t("Enabled") : t("Disabled")}
  </summary>
  {#if busy}<p role="status">{t("Updating…")}</p>{/if}
  {#if error}<p role="alert" in:appear>{message(error)}</p>{/if}
  {#if codes.length}
    {#if visible && open}
      <section class="secret">
        <strong>
          {t("Save these single-use backup codes now. They appear once.")}
        </strong>
        {#each codes as code}<code>{code}</code>{/each}
        <button onclick={() => (codes = [])}>{t("Dismiss")}</button>
      </section>
    {/if}
  {:else if !enabled && !secret}
    <button disabled={busy} onclick={() => update()}>
      {t("Set up authenticator")}
    </button>
  {:else}
    {#if secret && visible && open}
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
