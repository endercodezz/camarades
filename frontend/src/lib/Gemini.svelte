<script lang="ts">
  import { onDestroy } from "svelte";
  import { request, type Snapshot } from "./api";
  import { t, message } from "./i18n.svelte";
  import { confirmAction } from "./Confirmation.svelte";
  import { formatDateTime } from "./format";

  let {
    token,
    accounts,
    save,
  }: {
    token: string;
    accounts?: Snapshot["gemini"];
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
  } = $props();

  let name = $state(""),
    project = $state(""),
    consent = $state(false),
    busy = $state(false),
    link = $state(""),
    error = $state("");
  const controller = new AbortController();
  const channel = new BroadcastChannel("camarades-gemini");
  channel.onmessage = () => {
    if (!link) return;
    link = name = project = "";
    consent = false;
    save();
  };
  onDestroy(() => {
    controller.abort();
    channel.close();
  });

  async function connect(event: SubmitEvent) {
    event.preventDefault();
    if (!consent || busy) return;
    busy = true;
    error = "";
    try {
      const result = await request<{ url: string }>(
        token,
        accounts ? "gemini/login" : "/me/gemini/login",
        "POST",
        { name, project, consent },
        controller.signal,
      );
      link = result.url;
    } catch (e) {
      error = e instanceof Error ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <h2>Gemini · Google OAuth</h2>
  <p>
    {t(
      "Requests use Vertex AI and may incur charges on this Google Cloud project. A Gemini subscription alone is insufficient.",
    )}
    {t(
      "Google grants broad cloud-platform access. Use an account with minimal project permissions.",
    )}
  </p>
  <p>
    {accounts
      ? t(
          "Publish a gemini-… model on Gemini OAuth. Administrator accounts serve all teams. The next eligible account is tried on a rate limit.",
        )
      : t(
          "After approval your account serves your team. When it reaches its limit, requests move to the next account.",
        )}
  </p>
  <form class="inline" onsubmit={connect}>
    <label>
      {t("Account label")}
      <input
        required
        maxlength="120"
        bind:value={name}
        disabled={busy || !!link}
        placeholder="Gemini"
      />
    </label>
    <label>
      {t("Google Cloud project ID")}
      <input
        required
        maxlength="30"
        bind:value={project}
        disabled={busy || !!link}
        placeholder="my-project-123"
        autocapitalize="off"
        spellcheck="false"
      />
    </label>
    <label class="consent">
      <input
        type="checkbox"
        required
        bind:checked={consent}
        disabled={busy || !!link}
      />
      {t(
        "I accept the risk of a Google account ban and agree to share access at my expense.",
      )}
    </label>
    {#if link}
      <a href={link} target="_blank" rel="noopener noreferrer">
        {t("Continue to Google")}
      </a>
      <button
        type="button"
        onclick={() => {
          link = "";
          consent = false;
        }}
      >
        {t("Start over")}
      </button>
    {:else}
      <button class="primary" disabled={!consent || busy}>
        {t("Sign in with Google")}
      </button>
    {/if}
  </form>
  {#if link}<p role="status">
      {t(
        "Complete sign-in within 10 minutes in this browser. Keep this tab open.",
      )}
    </p>{/if}
  {#if error}<p role="alert">{message(error)}</p>{/if}
  {#if accounts?.length}
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th>{t("Account label")}</th><th>{t("Google Cloud project ID")}</th>
            <th>{t("Status")}</th><th>{t("Actions")}</th>
          </tr>
        </thead>
        <tbody>
          {#each accounts as account (account.id)}
            <tr>
              <td>
                {account.name}
                {#if account.owner}<br /><small class="detail">
                    {t("Offered by")}
                    {account.owner}
                  </small>{#if account.moved}<br /><small class="detail">
                    {t("The owner moved to another team, so this account no longer serves the old one.")}
                  </small>{/if}{/if}
              </td>
              <td><code>{account.project}</code></td>
              <td>
                {account.status === "pending"
                  ? t("Awaiting approval")
                  : account.status === "rejected"
                    ? t("Rejected")
                    : !account.enabled
                      ? t("Disabled")
                      : account.paused
                        ? t("Paused until") +
                          " " +
                          formatDateTime(account.paused)
                        : t("Enabled")}
              </td>
              <td>
                <div class="actions">
                  {#if account.status === "pending"}
                    <button
                      class="primary"
                      onclick={() =>
                        save("gemini/" + account.id + "/approve", "POST")}
                    >
                      {t("Approve")}
                    </button>
                    <button
                      onclick={() =>
                        save("gemini/" + account.id + "/reject", "POST")}
                    >
                      {t("Reject")}
                    </button>
                  {:else if account.status === "approved"}
                    {#if account.paused && account.enabled}
                      <button
                        onclick={() =>
                          save("gemini/" + account.id, "PATCH", { enabled: true })}
                      >
                        {t("End pause")}
                      </button>
                    {/if}
                    <button
                      onclick={() =>
                        save("gemini/" + account.id, "PATCH", {
                          enabled: !account.enabled,
                        })}
                    >
                      {account.enabled ? t("Disable") : t("Enable")}
                    </button>
                  {/if}
                  <button
                    onclick={async () => {
                      if (
                        await confirmAction(
                          t("Remove") + " " + account.name + "?",
                        )
                      )
                        save("gemini/" + account.id, "DELETE");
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
  a {
    color: var(--accent);
  }
</style>
