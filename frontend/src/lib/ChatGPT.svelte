<script lang="ts">
  import { confirmAction } from "./Confirmation.svelte";
  import { onDestroy } from "svelte";
  import { addedRows, appear } from "./motion";
  const highlight = addedRows();
  import { t, message } from "./i18n.svelte";
  import { formatDateTime } from "./format";
  import type { Snapshot } from "./api";

  let {
    token,
    active,
    accounts,
    save,
    endpoint = "/admin/chatgpt/",
  }: {
    token: string;
    active: boolean;
    accounts: Snapshot["chatgpt"];
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
    // Members connect through their own endpoint and must accept the terms.
    endpoint?: string;
  } = $props();
  const member = $derived(endpoint !== "/admin/chatgpt/");
  let name = $state(""),
    consent = $state(false),
    error = $state(""),
    code = $state(""),
    url = $state("");
  let pending = $state<AbortController>();
  let upload: HTMLInputElement;
  function cancel() {
    pending?.abort();
    code = "";
    url = "";
  }
  onDestroy(cancel);
  $effect(() => {
    if (!active && pending) cancel();
  });

  async function connect(path: string, file?: File) {
    if (pending) return;
    const control = new AbortController();
    pending = control;
    error = "";
    try {
      let auth: unknown;
      if (file) {
        if (file.size > 65536) throw new Error("Invalid Codex auth.json");
        try {
          auth = JSON.parse(await file.text());
        } catch {
          throw new Error("Invalid Codex auth.json");
        }
      }
      const response = await fetch(endpoint + path, {
        method: "POST",
        redirect: "error",
        headers: {
          Authorization: "Bearer " + token,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({ name, auth, consent }),
        signal: control.signal,
      });
      if (!response.ok) throw new Error((await response.json()).error.message);
      if (!response.body) throw new Error("Codex connection failed");
      const reader = response.body
        .pipeThrough(new TextDecoderStream())
        .getReader();
      let buffer = "";
      for (;;) {
        const chunk = await reader.read();
        if (chunk.done) throw new Error("Codex connection failed");
        buffer += chunk.value;
        const lines = buffer.split("\n");
        buffer = lines.pop() ?? "";
        for (const line of lines) {
          const event = JSON.parse(line);
          if (event.failure) throw new Error(event.failure);
          if (
            event.code &&
            event.url === "https://auth.openai.com/codex/device"
          ) {
            url = event.url;
            code = event.code;
          }
          if (event.id) {
            if (!path.endsWith("/refresh")) {
              name = "";
              consent = false;
            }
            if (!control.signal.aborted) await save();
            return;
          }
        }
      }
    } catch (e) {
      if (!control.signal.aborted)
        error = e instanceof Error ? e.message : "Codex connection failed";
    } finally {
      pending = undefined;
      code = "";
      url = "";
    }
  }
</script>

<section>
  <h2>ChatGPT · Codex</h2>
  <p>
    {member
      ? t(
          "After approval your account serves your team. When it reaches its limit, requests move to the next account.",
        )
      : t(
          "Publish a model on the ChatGPT Codex provider to use these accounts with team API keys. Accounts are used from top to bottom. When one reaches its limit, requests move to the next.",
        )}
  </p>
  <form
    class="inline"
    onsubmit={(e) => {
      e.preventDefault();
      connect("login");
    }}
  >
    <label>
      {t("Account label")}<input
        required
        bind:value={name}
        maxlength="120"
        disabled={!!pending}
        placeholder="Codex"
      />
    </label>
    <label class="consent">
      <input type="checkbox" bind:checked={consent} disabled={!!pending} required />
      {t("I understand the account may be banned and agree to share it with my team.")}
    </label>
    {#if pending}
      <button type="button" onclick={cancel}>{t("Cancel")}</button>
    {:else}
      <button class="primary" disabled={!consent}
        >{t("Sign in with ChatGPT")}</button
      >
      <button
        type="button"
        disabled={!name.trim() || !consent}
        onclick={() => upload.click()}
      >
        {t("Import auth.json")}
      </button>
    {/if}
    <input
      hidden
      type="file"
      accept=".json,application/json"
      bind:this={upload}
      onchange={() => {
        const f = upload.files?.[0];
        upload.value = "";
        if (f) connect("import", f);
      }}
    />
  </form>
  {#if code && active}
    <div class="setup">
      <a href={url} target="_blank" rel="noopener noreferrer">
        {t("Open OpenAI and enter the device code")}
      </a>
      <strong>{code}</strong>
      <p>{t("Keep this page open. Never share your code.")}</p>
    </div>
  {:else if pending}<p role="status">{t("Contacting Codex…")}</p>{/if}
  {#if error}<p role="alert" in:appear>{message(error)}</p>{/if}
  {#if accounts.length}
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th>{t("Account label")}</th><th>{t("Codex limits")}</th><th>
              {t("Last checked")}
            </th><th>{t("Status")}</th><th>{t("Actions")}</th>
          </tr>
        </thead>
        <tbody>
          {#each accounts as account (account.id)}
            <tr {@attach highlight}>
              <td>
                {account.name}{#if account.owner}<br /><small class="detail"
                    >{t("Offered by")} {account.owner}</small
                  >{#if account.moved}<br /><small class="detail">
                    {t("The owner moved to another team, so this account no longer serves the old one.")}
                  </small>{/if}{/if}
              </td><td>
                {#if account.limits?.primary || account.limits?.secondary}
                  {#each [account.limits.primary, account.limits.secondary] as win}
                    {#if win}<div>
                        {win.windowDurationMins ?? "—"}
                        {t("min")} · {100 - win.usedPercent}% {t("left")}
                        {#if win.resetsAt}<br />{t("Reset")} · {formatDateTime(
                            new Date(win.resetsAt * 1000).toISOString(),
                          )}{/if}
                      </div>{/if}
                  {/each}
                {:else}{t("Limits unavailable")}{/if}
              </td><td data-label={t("Last checked")}>
                {formatDateTime(account.checked)}
              </td>
              <td>
                {account.status !== "approved"
                  ? account.status === "pending"
                    ? t("Awaiting approval")
                    : t("Rejected")
                  : !account.enabled
                  ? t("Disabled")
                  : account.paused
                    ? t("Paused until") + " " + formatDateTime(account.paused)
                    : t("Enabled")}
              </td>
              <td>
                <div class="actions">
                  {#if account.status === "pending"}
                    <button
                      class="primary"
                      disabled={!!pending}
                      onclick={() =>
                        save("chatgpt/" + account.id + "/approve", "POST")}
                    >
                      {t("Approve")}
                    </button>
                    <button
                      disabled={!!pending}
                      onclick={() =>
                        save("chatgpt/" + account.id + "/reject", "POST")}
                    >
                      {t("Reject")}
                    </button>
                  {/if}
                  {#if account.paused && account.enabled}
                    <button
                      disabled={!!pending}
                      onclick={() =>
                        save("chatgpt/" + account.id, "PATCH", { enabled: true })}
                    >
                      {t("End pause")}
                    </button>
                  {/if}
                  <button
                    disabled={!!pending}
                    onclick={() =>
                      save("chatgpt/" + account.id, "PATCH", {
                        enabled: !account.enabled,
                      })}
                  >
                    {account.enabled ? t("Disable") : t("Enable")}
                  </button>
                  <button
                    disabled={!!pending}
                    onclick={() => connect(account.id + "/refresh")}
                  >
                    {t("Refresh")}
                  </button>
                  <button
                    disabled={!!pending}
                    onclick={async () => {
                      if (
                        await confirmAction(
                          t("Remove") + " " + account.name + "?",
                        )
                      )
                        save("chatgpt/" + account.id, "DELETE");
                    }}
                  >
                    {t("Remove")}
                  </button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  section {
    margin-bottom: 36px;
  }
  strong {
    display: block;
    font-size: 24px;
    letter-spacing: 0.06em;
    margin: 8px 0;
    user-select: all;
  }
  a {
    color: var(--accent);
  }
</style>
