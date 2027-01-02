<script lang="ts">
  import { onDestroy } from "svelte";
  import { request } from "./api";
  import { t, message } from "./i18n.svelte";

  let {
    token,
    save,
    member,
  }: {
    token: string;
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
    member: boolean;
  } = $props();

  const path = $derived(member ? "/me/antigravity/" : "antigravity/");
  let name = $state(""),
    consent = $state(false),
    busy = $state(false),
    link = $state(""),
    ticket = $state(""),
    callback = $state(""),
    error = $state("");
  let upload = $state<HTMLInputElement>();
  const controller = new AbortController();
  onDestroy(() => controller.abort());

  function restart() {
    link = ticket = callback = error = "";
    consent = false;
  }

  async function run(action: () => Promise<void>) {
    if (busy || !consent) return;
    busy = true;
    error = "";
    try {
      await action();
    } catch (e) {
      if (!controller.signal.aborted)
        error = e instanceof Error ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }

  async function connect(body: object) {
    await request(
      token,
      path + "import",
      "POST",
      { name, consent, ...body },
      controller.signal,
      // Google may create the subscription project on the first sign-in.
      60000,
    );
    restart();
    name = "";
    await save();
  }

  const submit = (event: SubmitEvent) => {
    event.preventDefault();
    return run(async () => {
      if (link) return connect({ ticket, callback });
      const result = await request<{ url: string; ticket: string }>(
        token,
        path + "login",
        "POST",
        { consent },
        controller.signal,
      );
      link = result.url;
      ticket = result.ticket;
    });
  };

  const importFile = (file: File) =>
    run(async () => {
      let auth: unknown;
      try {
        if (file.size > 32768) throw new Error();
        auth = JSON.parse(await file.text());
      } catch {
        throw new Error("Invalid Antigravity account file");
      }
      await connect({ auth });
    });
</script>

<p>
  {t(
    "Connect your own Google account with an Antigravity subscription. No Google Cloud project or OAuth client is needed.",
  )}
  {member
    ? t(
        "After approval your account serves your team. When it reaches its limit, requests move to the next account.",
      )
    : t(
        "Administrator accounts serve all teams. When a model reaches its limit, requests move to the next account.",
      )}
</p>
<p class="notice warning" role="note">
  {t(
    "Google does not allow using a subscription outside its own applications and may suspend the account. Do not connect your main account.",
  )}
</p>
<form class="inline" onsubmit={submit}>
  <label>
    {t("Account label")}
    <input
      required
      maxlength="120"
      bind:value={name}
      disabled={busy}
      placeholder="Antigravity"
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
    <ol>
      <li>
        <a href={link} target="_blank" rel="noopener noreferrer">
          {t("Continue to Google")}
        </a>
      </li>
      <li>
        {t(
          "After sign-in the browser opens a localhost page that does not load. This is expected: copy its full address.",
        )}
      </li>
    </ol>
    <label class="wide">
      {t("Address of the page that did not load")}
      <input
        required
        autocomplete="off"
        spellcheck="false"
        bind:value={callback}
        disabled={busy}
        placeholder="http://localhost:51121/oauth-callback?…"
      />
    </label>
    <button class="primary" disabled={busy}>{t("Connect account")}</button>
    <button type="button" disabled={busy} onclick={restart}>
      {t("Start over")}
    </button>
  {:else}
    <button class="primary" disabled={!consent || busy}>
      {t("Sign in with Google")}
    </button>
    <button
      type="button"
      disabled={!consent || busy || !name.trim()}
      onclick={() => upload?.click()}
    >
      {t("Import JSON file")}
    </button>
    <input
      bind:this={upload}
      type="file"
      accept="application/json,.json"
      hidden
      onchange={() => {
        const file = upload?.files?.[0];
        if (upload) upload.value = "";
        if (file) importFile(file);
      }}
    />
  {/if}
</form>
{#if error}<p role="alert">{message(error)}</p>{/if}

<style>
  ol {
    flex-basis: 100%;
    margin: 0;
    padding-left: 20px;
  }
  a {
    color: var(--accent);
  }
</style>
