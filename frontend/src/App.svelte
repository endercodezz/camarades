<script lang="ts">
  import { t, locale, switchLanguage, message } from "./lib/i18n.svelte";
  import Icon from "./lib/Icon.svelte";
  import Logs from "./lib/Logs.svelte";
  import Chat from "./lib/Chat.svelte";
  import ChatGPT from "./lib/ChatGPT.svelte";
  import Resources from "./lib/Resources.svelte";
  import Factor from "./lib/Factor.svelte";
  import Records from "./lib/Records.svelte";
  import Teams from "./lib/Teams.svelte";
  import MemberPage from "./lib/Member.svelte";
  import { request, type Snapshot, type Member } from "./lib/api";
  import { createThemeStore } from "./lib/theme.svelte";
  const theme = createThemeStore();
  theme.apply(theme.resolved);
  const pages = $derived([
    t("Overview"),
    t("Providers"),
    t("Models"),
    t("API Keys"),
    t("Usage"),
    t("Logs"),
    t("Settings"),
    t("Data"),
    t("Test chat"),
  ]);
  const icons = [
    "overview",
    "provider",
    "proxy",
    "key",
    "usage",
    "logs",
    "settings",
    "records",
    "chat",
  ];
  let page = $state<number>(0);
  let token = $state(""),
    error = $state(""),
    issued = $state(""),
    chatKey = $state(""),
    busy = $state(false);
  let data = $state<Snapshot>();
  let passwordChanged = $state(false);
  let username = $state(""),
    password = $state(""),
    code = $state(""),
    twoFactor = $state(false),
    issuedPassword = $state(false),
    member = $state<Member>();
  async function login() {
    passwordChanged = false;
    busy = true;
    error = "";
    try {
      const login = await request<{
        token: string;
        role: string;
        twoFactor: boolean;
      }>("", "/auth/login", "POST", {
        name: username,
        password,
        code: code.trim(),
      });
      token = login.token;
      twoFactor = login.twoFactor;
      code = "";
      password = "";
      if (login.role === "user") {
        member = await request<Member>(token, "/me");
        return;
      }
      await refresh();
    } catch (e) {
      error = e instanceof Error ? e.message : "Network";
    } finally {
      busy = false;
    }
  }
  async function refreshMember() {
    error = "";
    const session = token;
    try {
      const result = await request<Member>(session, "/me");
      if (token === session) member = result;
    } catch {
      if (token === session) logout();
    }
  }
  let updated = $state(0);
  const next = $derived(
    !data?.providers.length ? 1 : !data.models.length ? 2 : 3,
  );
  const endpoint = location.origin + "/v1";
  function navigate(n: number) {
    page = n;
    error = "";
    issued = "";
  }
  async function refresh() {
    data = await request<Snapshot>(token);

    updated = Date.now();
  }
  async function save(path = "", method = "GET", payload?: object) {
    if (busy) return false;
    busy = true;
    error = "";
    try {
      if (path) {
        const result = await request<
          { key?: string; password?: string } | undefined
        >(token, path, method, payload);
        if (result?.key || result?.password) {
          issuedPassword = !!result.password;
          issued = result.password ?? result.key ?? "";
          if (result.key) chatKey = result.key;
        }
      }
      await refresh();
      return true;
    } catch (e) {
      error = e instanceof Error ? e.message : "Network";
      return false;
    } finally {
      busy = false;
    }
  }
  async function changePassword(
    event: SubmitEvent & { currentTarget: HTMLFormElement },
  ) {
    event.preventDefault();
    if (busy) return;
    const form = new FormData(event.currentTarget);
    busy = true;
    error = "";
    try {
      await request(token, "/auth/password", "POST", {
        currentPassword: form.get("currentPassword"),
        newPassword: form.get("newPassword"),
      });
      token = "";
      logout();
      passwordChanged = true;
    } catch (e) {
      error = e instanceof Error ? e.message : "Network";
    } finally {
      busy = false;
    }
  }
  function logout() {
    if (token.startsWith("cm-session-"))
      void request(token, "/auth/logout", "POST").catch(() => {});
    password = "";
    username = "";
    member = undefined;
    chatKey = "";
    twoFactor = false;
    code = "";
    token = "";
    data = undefined;
    navigate(0);
  }
</script>

{#snippet passwordForm()}
  <Factor {token} bind:enabled={twoFactor} bind:busy />
  <details>
    <summary>{t("Change my password")}</summary>
    <p>{t("You’ll be signed out on all devices.")}</p>
    <form class="inline" onsubmit={changePassword}>
      <label>
        {t("Current password")}<input
          type="password"
          name="currentPassword"
          autocomplete="current-password"
          required
        />
      </label>
      <label>
        {t("New password (12+ characters)")}<input
          type="password"
          name="newPassword"
          autocomplete="new-password"
          minlength="12"
          required
        />
      </label>
      <button class="primary" disabled={busy}>{t("Change my password")}</button>
    </form>
  </details>
{/snippet}

{#snippet brand()}
  <div class="brand">
    <svg
      width="32"
      height="32"
      viewBox="0 0 32 32"
      fill="none"
      aria-hidden="true"
    >
      <path
        stroke="currentColor"
        stroke-width="4"
        d="M27 9 16 3 5 9v14l11 6 11-6M22 12l-6-3-6 3v8l6 3 6-3"
      />
    </svg>Camarades
  </div>
{/snippet}
{#snippet themeButton()}
  <button
    type="button"
    class="language"
    aria-label={locale.code === "ru" ? "English" : "Русский"}
    title={locale.code === "ru" ? "English" : "Русский"}
    onclick={switchLanguage}
  >
    {locale.code === "ru" ? "EN" : "RU"}
  </button>
  <button
    type="button"
    aria-label={t("Switch theme")}
    title={t("Switch theme")}
    onclick={() => theme.set(theme.resolved === "dark" ? "light" : "dark")}
  >
    <Icon name={theme.resolved === "dark" ? "sun" : "moon"} size={18} />
  </button>
{/snippet}
{#if member}
  <main class="member">
    <header>
      {@render brand()}
      <div class="actions">
        {@render themeButton()}<button
          aria-label={t("Refresh")}
          onclick={refreshMember}
          disabled={busy}
        >
          <Icon name="refresh" size={16} />
        </button><button disabled={busy} onclick={logout}>
          {t("Sign out")}
        </button>
      </div>
    </header>
    {#if error}<p role="alert">{message(error)}</p>{/if}
    {@render passwordForm()}
    <MemberPage info={member} />
    <h2>{t("Test chat")}</h2>
    <Chat bind:key={chatKey} />
  </main>
{:else if !data}
  <div class="login">
    <form
      onsubmit={(e) => {
        e.preventDefault();
        login();
      }}
    >
      <div class="row">
        {@render brand()}
        <div class="actions">{@render themeButton()}</div>
      </div>
      <h1>{t("Gateway sign-in")}</h1>
      {#if passwordChanged}<p role="status">
          {t("Password changed. Sign in again.")}
        </p>{/if}

      <label>
        {t("Username")}<input
          required
          autocomplete="username"
          bind:value={username}
        />
      </label>
      <label>
        {t("Password")}<input
          type="password"
          required
          autocomplete="current-password"
          bind:value={password}
        />
      </label>
      <label>
        {t("Authenticator or backup code (if enabled)")}<input
          autocomplete="one-time-code"
          bind:value={code}
        />
      </label>
      {#if error}<p role="alert">{message(error)}</p>{/if}
      <button class="primary" disabled={busy}>
        {busy ? t("Connecting…") : t("Sign in")}
      </button>
    </form>
  </div>
{:else}
  <div class="shell">
    <aside>
      {@render brand()}
      <nav>
        {#each pages as title, i}
          <button
            class={{ active: page === i }}
            disabled={busy}
            aria-current={page === i ? "page" : undefined}
            onclick={() => navigate(i)}
          >
            <Icon name={icons[i]} size={18} />{title}
          </button>
        {/each}
      </nav>
      <div class="bottom">
        {@render themeButton()}<button disabled={busy} onclick={logout}>
          <Icon name="logout" size={17} />{t("Sign out")}
        </button>
      </div>
    </aside>
    <main>
      <header>
        <h1>{pages[page]}</h1>
        <button disabled={busy} onclick={() => save()}>
          <Icon name="refresh" size={16} />{busy
            ? t("Updating…")
            : new Date(updated).toLocaleTimeString(locale.code)}
        </button>
      </header>
      {#if error}<p role="alert">{message(error)}</p>{/if}
      {#if issued}<section class="secret">
          <div class="row">
            <strong>
              {issuedPassword
                ? t("Save this password now. It appears once.")
                : t("Save this key now. It appears once.")}
            </strong><button onclick={() => (issued = "")}>
              {t("Dismiss")}
            </button>
          </div>
          <code>{issued}</code>
        </section>{/if}
      <fieldset disabled={busy}>
        {#if page === 0}
          <section class="summary">
            <div class="row">
              <h2>{data.team.name} · {t("Team requests today")}</h2>
              <span>{t("Resets at 00:00 UTC")}</span>
            </div>
            <div class="count">
              {data.team.used.toLocaleString(locale.code)}
              <small>/ {data.team.daily.toLocaleString(locale.code)}</small>
            </div>
            <progress max={data.team.daily} value={data.team.used}></progress>
            <div class="links">
              <button onclick={() => navigate(1)}>
                {t("Enabled providers")} · {data.providers.filter(
                  (x) => x.enabled,
                ).length}
              </button>
              <button onclick={() => navigate(2)}>
                {t("Available models")} · {data.models.filter(
                  (x) => x.available,
                ).length}
              </button>
              <button onclick={() => navigate(3)}>
                {t("Active keys")} · {data.keys.filter((x) => x.enabled).length}
              </button>
            </div>
          </section>
          {#if !data.providers.length || !data.models.length || !data.keys.length}
            <div class="setup row">
              <div>
                <h2>
                  {[
                    "",
                    t("Connect a provider"),
                    t("Publish a model"),
                    t("Issue a personal key"),
                  ][next]}
                </h2>
                <p>
                  {[
                    "",
                    t("Use an authorized API key and its HTTPS endpoint."),
                    t("Use the exact model ID from your provider."),
                    t("Create a key for each team member."),
                  ][next]}
                </p>
              </div>
              <button class="primary" onclick={() => navigate(next)}>
                {pages[next]}<Icon name="chevron" size={16} />
              </button>
            </div>
          {/if}
          <div class="row">
            <h2>{t("Recent requests")}</h2>
            <button onclick={() => navigate(5)}>{t("View logs")}</button>
          </div>
          <Logs entries={data.logs.slice(0, 6)} />
        {:else if page >= 1 && page <= 3}
          {#if page === 1}<ChatGPT
              {token}
              accounts={data.chatgpt}
              {save}
            />{/if}{#key page}<Resources
              {data}
              {save}
              kind={page === 1 ? "providers" : page === 2 ? "models" : "keys"}
            />{/key}
        {:else if page === 4}
          <h2>{t("Requests over seven days · UTC")}</h2>
          {#each data.usage as day}
            <div class="day">
              <span>{day.date}</span><progress
                max={Math.max(1, ...data.usage.map((d) => d.count))}
                value={day.count}
              ></progress><b>{day.count}</b><span>
                {t("Failed")} · {day.errors}
              </span>
            </div>
          {/each}
          <h2>{t("Team limits")}</h2>
          {#each data.teams as g}<div class="day">
              <b>{g.name}</b><progress max={g.daily} value={g.used}
              ></progress><span>{g.used} / {g.daily}</span>
            </div>{/each}
          <h2>{t("Personal limits today")}</h2>
          {#each data.keys as k}<div class="day">
              <span>{k.name} · {k.id}</span><progress
                max={k.daily}
                value={k.used}
              ></progress><b>{k.used} / {k.daily}</b>
            </div>{:else}<p>{t("No keys issued.")}</p>{/each}
        {:else if page === 5}
          <h2>{t("Last 100 requests")}</h2>
          <Logs entries={data.logs} />
        {:else if page === 7}
          <Records {data} {save} />
        {:else if page === 8}
          <Chat bind:key={chatKey} />
        {:else}
          {@render passwordForm()}
          <Teams {save} {data} />
          <h2>{t("Client base URL")}</h2>
          <code>{endpoint}</code>
          <p>
            {t(
              "Use a personal key with this endpoint. Remote clients need the team’s HTTPS address.",
            )}
          </p>
          <label>
            {t("Color scheme")}<select
              value={theme.theme}
              onchange={(e) =>
                theme.set(e.currentTarget.value as "system" | "light" | "dark")}
            >
              <option value="system">{t("System")}</option><option
                value="light"
              >
                {t("Light")}
              </option><option value="dark">{t("Dark")}</option>
            </select>
          </label>
        {/if}
      </fieldset>
    </main>
  </div>
{/if}
