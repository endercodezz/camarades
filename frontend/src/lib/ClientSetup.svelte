<script lang="ts">
  import { request, RequestError } from "./api";
  import { message, t } from "./i18n.svelte";
  import { formatDateTime } from "./format";
  import Icon from "./Icon.svelte";
  import CodeBlock from "./CodeBlock.svelte";
  // Connects OpenCode with one command. The command carries a one-time code,
  // never the key, so nothing secret stays in the shell history.
  let { secret = "" }: { secret?: string } = $props();
  type Setup = { code: string; expires: string; models: number; config: object };
  const windows = !/Mac|Linux|Android|iPhone|iPad/i.test(navigator.userAgent);
  let system = $state<"windows" | "unix">(windows ? "windows" : "unix"),
    typed = $state(""),
    setup = $state<Setup>(),
    busy = $state(false),
    expired = $state(false),
    error = $state("");
  const origin = location.origin;
  function command(argument: string) {
    return system === "windows"
      ? `& ([scriptblock]::Create((irm ${origin}/connect/opencode.ps1))) ${argument}`
      : `curl -fsSL ${origin}/connect/opencode.sh | sh -s -- ${argument}`;
  }
  const folder = $derived(system === "windows" ? "%USERPROFILE%\\" : "~/");
  const place = (path: string) =>
    folder + (system === "windows" ? path.replaceAll("/", "\\") : path);

  async function connect(
    event: SubmitEvent & { currentTarget: HTMLFormElement },
  ) {
    event.preventDefault();
    const form = event.currentTarget;
    busy = true;
    error = "";
    try {
      setup = await request<Setup>(
        secret || typed.trim(),
        "/connect/codes",
        "POST",
        { client: "opencode", origin },
      );
      expired = false;
      form.reset();
      typed = "";
    } catch (e) {
      error = e instanceof RequestError ? e.message : "Connection failed";
    } finally {
      busy = false;
    }
  }
  $effect(() => {
    if (!setup) return;
    const timer = setTimeout(
      () => (expired = true),
      Date.parse(setup.expires) - Date.now(),
    );
    return () => clearTimeout(timer);
  });
</script>

<div class="setup-client">
  <form onsubmit={connect}>
    {#if !secret}
      <label>
        {t("Your API key")}<input
          type="password"
          autocomplete="off"
          required
          placeholder="sk-cm-…"
          bind:value={typed}
        />
        <small class="detail">
          {t("The key you saved when it was issued. It is not stored in the browser.")}
        </small>
      </label>
    {/if}
    <button class={{ primary: !setup || expired }} disabled={busy}>
      <Icon name="key" size={16} />
      {setup ? t("New command") : t("Connect OpenCode")}
    </button>
    <span role="status" class="bad">{error ? message(error) : ""}</span>
  </form>

  {#if setup}
    <div class="systems" role="group" aria-label={t("Operating system")}>
      <button
        type="button"
        aria-pressed={system === "windows"}
        onclick={() => (system = "windows")}>Windows · PowerShell</button
      >
      <button
        type="button"
        aria-pressed={system === "unix"}
        onclick={() => (system = "unix")}>Linux · macOS</button
      >
    </div>
    {#if expired}
      <p>{t("This command has expired. Create a new one.")}</p>
    {:else}
      <CodeBlock
        title={t("Run this command, then start opencode")}
        text={command(origin + " " + setup.code)}
      />
      <p class="hint">
        {t("Works once, until")}
        {formatDateTime(setup.expires)}. {t("Models in OpenCode")}: {setup.models}.
        {t(
          "It adds Camarades to your OpenCode configuration, keeps your settings and saves a copy of the file first. OpenCode 2 updates the model list by itself. For OpenCode 1 run a new command.",
        )}
      </p>
    {/if}
    <details>
      <summary>{t("Set up manually")}</summary>
      <ol>
        <li>
          {t("Create this file with a text editor and put only your key in it:")}
          <code>{place(".config/camarades/opencode.key")}</code>
        </li>
        <li>
          {t("Add this block to the OpenCode configuration. If the file exists, merge the provider and providers sections:")}
          <code>{place(".config/opencode/opencode.json")}</code>
          <CodeBlock title="opencode.json" text={JSON.stringify(setup.config, null, 2)} />
        </li>
        <li>{t("Start opencode and pick a model with /models.")}</li>
      </ol>
    </details>
    <details>
      <summary>{t("Disconnect OpenCode")}</summary>
      <CodeBlock
        title={t("Removes only Camarades from the configuration")}
        text={command("remove")}
      />
    </details>
  {/if}
</div>

<style>
  .setup-client {
    display: grid;
    gap: 12px;
    min-width: 0;
  }
  form {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 8px 12px;
  }
  form label {
    display: grid;
    gap: 4px;
    flex: 1 1 18rem;
  }
  .systems {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .systems [aria-pressed="true"] {
    background: var(--selected);
    color: var(--accent);
    border-color: var(--accent);
  }
  p {
    margin: 0;
  }
  summary {
    cursor: pointer;
  }
  ol {
    display: grid;
    gap: 12px;
    padding-left: 20px;
  }
  li {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .bad {
    color: var(--error);
  }
</style>
