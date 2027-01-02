<script lang="ts">
  import ProviderKey from "./ProviderKey.svelte";
  import Antigravity from "./Antigravity.svelte";
  import ConnectionStatus from "./ConnectionStatus.svelte";
  import { connectionStatus } from "./diagnostics";
  import { onDestroy } from "svelte";
  import { request, type Snapshot } from "./api";
  import { t, message } from "./i18n.svelte";
  import { confirmAction } from "./Confirmation.svelte";

  let {
    token,
    accounts,
    save,
  }: {
    token: string;
    accounts?: Snapshot["gemini"];
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
  } = $props();

  const redirectURI = window.location.origin + "/auth/gemini/callback";
  let custom = $state(false),
    clientID = $state(""),
    clientSecret = $state(""),
    clientConsent = $state(false);
  function resetClient() {
    custom = clientConsent = false;
    clientID = clientSecret = "";
  }
  async function saveClient(event: SubmitEvent) {
    event.preventDefault();
    if (!accounts || busy || !clientConsent) return;
    busy = true;
    try {
      if (
        await save("gemini/client", "POST", {
          client: { clientID, clientSecret, redirectURI },
          consent: clientConsent,
        })
      ) {
        resetClient();
        error = "";
      }
    } finally {
      busy = false;
    }
  }
  let mode = $state<"subscription" | "key" | "vertex">("subscription");
  function choose(next: typeof mode) {
    mode = next;
    resetClient();
    consent = false;
    error = "";
  }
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
        {
          name,
          project,
          consent,
          client:
            !accounts && custom
              ? { clientID, clientSecret, redirectURI }
              : undefined,
        },
        controller.signal,
      );
      link = result.url;
      resetClient();
    } catch (e) {
      error = e instanceof Error ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }
</script>

<section>
  <h2>Google · Gemini</h2>
  <div class="actions">
    <button
      type="button"
      aria-pressed={mode === "subscription"}
      disabled={busy || !!link}
      onclick={() => choose("subscription")}
    >
      {t("Antigravity subscription")}
    </button>
    <button
      type="button"
      aria-pressed={mode === "key"}
      disabled={busy || !!link}
      onclick={() => choose("key")}
    >
      {t("Gemini (API key)")}
    </button>
    <button
      type="button"
      aria-pressed={mode === "vertex"}
      disabled={busy || !!link}
      onclick={() => choose("vertex")}
    >
      Vertex AI
    </button>
  </div>
  {#if mode === "subscription"}
    <Antigravity {token} {save} member={!accounts} />
  {:else if mode === "key"}
    <p>
      {t(
        "Paste the Gemini API key from Google AI Studio that you use with Antigravity CLI. Requests use the key’s quota.",
      )}
    </p>
    <ProviderKey {token} {save} google member={!accounts} />
  {:else}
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
    {#snippet clientFields()}
      <p>
        {t("Register this redirect URI in Google Cloud")}
        <code>{redirectURI}</code>
      </p>
      <label>
        Client ID<input
          required
          maxlength="512"
          autocomplete="off"
          bind:value={clientID}
          oninput={() => {
            clientConsent = consent = false;
          }}
          disabled={busy}
        />
      </label>
      <label>
        Client secret<input
          required
          type="password"
          maxlength="1024"
          autocomplete="off"
          bind:value={clientSecret}
          oninput={() => {
            clientConsent = consent = false;
          }}
          disabled={busy}
        />
      </label>
    {/snippet}
    {#if accounts}
      <details>
        <summary>{t("Configure shared Google OAuth client")}</summary>
        <form class="inline" onsubmit={saveClient}>
          {@render clientFields()}
          <label class="consent">
            <input
              type="checkbox"
              required
              bind:checked={clientConsent}
              disabled={busy}
            />
            {t(
              "I accept the risk of a Google ban and authorize this OAuth client for all teams.",
            )}
          </label>
          <button disabled={!clientConsent || busy || !!link}>
            {t("Save OAuth client")}
          </button>
        </form>
      </details>
    {/if}
    <form class="inline" onsubmit={connect}>
      {#if !accounts && !link}
        <label class="consent">
          <input
            type="checkbox"
            bind:checked={custom}
            disabled={busy}
            onchange={() => {
              consent = false;
              clientID = clientSecret = "";
              error = "";
            }}
          />
          {t("Use my own OAuth client for this account")}
        </label>
        {#if custom}{@render clientFields()}{/if}
      {/if}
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
  {/if}
  {#if accounts?.length}
    <h3>{t("Google accounts")}</h3>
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
                      {t(
                        "The owner moved to another team, so this account no longer serves the old one.",
                      )}
                    </small>{/if}{/if}
              </td>
              <td>
                {account.kind === "antigravity" ? "Antigravity" : "Vertex AI"}<br />
                <code>{account.project}</code>
              </td>
              <td>
                <ConnectionStatus result={connectionStatus(account)} />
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
                          save("gemini/" + account.id, "PATCH", {
                            enabled: true,
                          })}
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
  [aria-pressed="true"] {
    color: var(--accent);
    border-color: currentColor;
  }
  details {
    margin: 16px 0;
  }
  summary {
    cursor: pointer;
  }
  code {
    overflow-wrap: anywhere;
  }
  section {
    margin-bottom: 36px;
  }
  a {
    color: var(--accent);
  }
</style>
