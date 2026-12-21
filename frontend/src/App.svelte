<script lang="ts">
  import { t, locale, message } from "./lib/i18n.svelte";
  import { tick } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import { appear } from "./lib/motion";
  import Meter from "./lib/Meter.svelte";
  import IssuedKey from "./lib/IssuedKey.svelte";
  import Topbar from "./lib/Topbar.svelte";
  import Overview from "./lib/Overview.svelte";
  import Confirmation, { confirmAction } from "./lib/Confirmation.svelte";
  import Icon from "./lib/Icon.svelte";
  import PublicInfo from "./lib/PublicInfo.svelte";
  import Home from "./lib/Home.svelte";
  import Login from "./lib/Login.svelte";
  import Chat from "./lib/Chat.svelte";
  import ChatGPT from "./lib/ChatGPT.svelte";
  import Gemini from "./lib/Gemini.svelte";
  import Factor from "./lib/Factor.svelte";
  import Records from "./lib/Records.svelte";
  import Logs from "./lib/Logs.svelte";
  import Resources from "./lib/Resources.svelte";
  import Team from "./lib/Team.svelte";
  import MemberPage from "./lib/Member.svelte";
  import { request, RequestError, type Snapshot, type Member } from "./lib/api";
  import { createThemeStore } from "./lib/theme.svelte";
  const theme = createThemeStore();
  theme.apply(theme.resolved);
  // Navigation follows the administrator's tasks, not database tables.
  const pages = $derived([
    t("Overview"),
    t("Team"),
    t("Providers and models"),
    t("Activity"),
    t("Test chat"),
    t("Settings"),
  ]);
  const TEAM = 1,
    PROVIDERS = 2,
    ACTIVITY = 3,
    CHAT = 4,
    SETTINGS = 5;
  let chatKey = $state("");
  let page = $state<number>(0);
  let token = $state(""),
    error = $state(""),
    // Keys and passwords appear once, on the team page where they were issued.
    issued = $state<{ value: string; password: boolean }>();
  const visited = new SvelteSet<number>();
  let backwards = $state(false);
  let pending = $state<"Saving…" | "Updating…">();
  let success = $state<"Saved" | "Updated">();
  const notice = $derived(pending ?? success);
  let successTimer: number;
  let active: AbortController | undefined;
  let passwordError = $state("");
  let factorBusy = $state(false);
  const saving = $derived(pending === "Saving…" || factorBusy);
  let data = $state<Snapshot>();
  // Why the sign-in form opened: after a password change or an expired session.
  let signInNotice = $state<"" | "password" | "expired">("");
  // An administrator without 2FA must enable it before the panel opens.
  let setup = $state(false);
  let twoFactor = $state(false),
    member = $state<Member>();
  const infoRoute = () => ["#terms", "#privacy"].includes(location.hash) ? location.hash : "";
  let info = $state(infoRoute());
  let showLogin = $state(location.hash === "#login");

  function publicRoute() {
    if (token) return;
    info = infoRoute();
    showLogin = location.hash === "#login";
    if (!showLogin) signInNotice = "";
    if (showLogin || info) window.scrollTo({ top: 0, behavior: "instant" });
  }
  function home() {
    history.replaceState(null, "", location.pathname + location.search);
    showLogin = false;
    info = "";
    signInNotice = "";
    window.scrollTo({ top: 0, behavior: "instant" });
  }
  function enter(
    session: string,
    hasFactor: boolean,
    snapshot?: Snapshot,
    profile?: Member,
  ) {
    home();
    token = session;
    twoFactor = hasFactor;
    data = snapshot;
    member = profile;
    setup = !snapshot && !profile;
    updated = Date.now();
  }
  let updated = $state(0);
  const endpoint = location.origin + "/v1";
  function navigate(n: number) {
    if (page === n) return;
    if (page === TEAM) issued = undefined;
    backwards = n < page;
    visited.add(n);
    page = n;
    error = "";
    passwordError = "";
    const fromNav = document.activeElement?.closest("nav");
    window.scrollTo({ top: 0, behavior: "instant" });
    if (!fromNav)
      tick().then(() =>
        document
          .querySelector<HTMLElement>(".shell h1")
          ?.focus({ preventScroll: true }),
      );
  }

  async function save(path = "", method = "GET", payload?: object) {
    if (saving) return false;
    // A write supersedes an in-flight read. Only the latest session can render results.
    active?.abort();
    const action = new AbortController();
    active = action;
    const { signal } = action;
    pending = path ? "Saving…" : "Updating…";
    clearTimeout(successTimer);
    success = undefined;
    error = "";
    passwordError = "";
    let committed = false;
    try {
      if (path) {
        const result = await request<
          { key?: string; password?: string } | undefined
        >(token, path, method, payload, signal);
        if (signal.aborted) return false;
        if (path === "/auth/password") {
          logout();
          signInNotice = "password";
          showLogin = true;
          return true;
        }
        if (result?.key) {
          issued = { value: result.key, password: false };
          chatKey = result.key;
        }
        if (result?.password) issued = { value: result.password, password: true };
        committed = true;
      }
      if (member) {
        const profile = await request<Member>(
          token,
          "/me",
          "GET",
          undefined,
          signal,
        );
        if (signal.aborted) return false;
        member = profile;
      } else {
        const snapshot = await request<Snapshot>(
          token,
          "state",
          "GET",
          undefined,
          signal,
        );
        if (signal.aborted) return false;
        data = snapshot;
        setup = false;
      }
      updated = Date.now();
      success = path ? "Saved" : "Updated";
      successTimer = window.setTimeout(() => (success = undefined), 2200);
      return true;
    } catch (e) {
      if (signal.aborted) return false;
      const reason = e instanceof Error ? e.message : "Network";
      if (path === "/auth/password") passwordError = reason;
      else if (e instanceof RequestError && e.status === 401) {
        logout();
        signInNotice = "expired";
        showLogin = true;
      }
      else if (e instanceof RequestError && e.status === 403 && !member) {
        data = undefined;
        setup = true;
      }
      else
        error = committed ? "Saved. Refresh to see the latest data." : reason;
      return committed;
    } finally {
      if (active === action) {
        active = undefined;
        pending = undefined;
      }
    }
  }

  function changePassword(
    event: SubmitEvent & { currentTarget: HTMLFormElement },
  ) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    save("/auth/password", "POST", {
      currentPassword: form.get("currentPassword"),
      newPassword: form.get("newPassword"),
    });
  }
  function logout() {
    active?.abort();
    active = undefined;
    clearTimeout(successTimer);
    success = pending = undefined;
    if (token.startsWith("cm-session-"))
      void request(token, "/auth/logout", "POST").catch(() => {});
    home();
    member = undefined;
    twoFactor = factorBusy = backwards = setup = false;
    issued = undefined;
    token = error = passwordError = chatKey = "";
    data = undefined;
    visited.clear();
    page = 0;
  }
</script>

<svelte:window onhashchange={publicRoute} />

{#snippet passwordForm()}
  <button
    disabled={saving}
    onclick={async () => {
      if (await confirmAction(t("Keep only this session?")))
        await save("/auth/logout-others", "POST");
    }}
  >
    {t("Sign out on other devices")}
  </button>
  <Factor
    {token}
    bind:enabled={twoFactor}
    bind:busy={factorBusy}
    visible={!!member || page === SETTINGS}
  />
  <details class="password">
    <summary>{t("Change my password")}</summary>
    <p>{t("You’ll be signed out on all devices.")}</p>
    <form
      class="inline"
      onsubmit={changePassword}
      oninput={() => (passwordError = "")}
    >
      <label>
        {t("Current password")}<input
          type="password"
          name="currentPassword"
          aria-invalid={passwordError === "Incorrect current password"}
          autocomplete="current-password"
          required
        />
      </label>
      <label>
        {t("New password (12+ characters)")}<input
          type="password"
          name="newPassword"
          aria-invalid={passwordError.startsWith("Choose a different password")}
          autocomplete="new-password"
          minlength="12"
          required
        />
      </label>
      <button class="primary" disabled={saving}>
        {t("Change my password")}
      </button>
      {#if passwordError}<p role="alert" in:appear>
          {message(passwordError)}
        </p>{/if}
    </form>
  </details>
{/snippet}

{#snippet refreshButton()}
  <button
    class={["refresh", { waiting: !!pending, success: !!success }]}
    aria-label={t("Refresh")}
    title={t("Refresh")}
    onclick={() => save()}
    disabled={!!pending || factorBusy}
  >
    <Icon name={success ? "check" : "refresh"} size={16} />
    {#if !member}
      {new Date(updated).toLocaleTimeString(locale.code, { hour12: false })}
    {/if}
  </button>
{/snippet}
{#snippet feedback()}
  <div class="feedback" role="status">
    {#if notice}
      <div in:appear>{t(notice)}</div>
    {/if}
  </div>
  {#if error}<p class="feedback" role="alert" in:appear>
      {message(error)}
      <button onclick={() => (error = "")}>{t("Dismiss")}</button>
    </p>{/if}
{/snippet}

<div id="top"></div>
<Topbar
  {theme}
  {page}
  {pages}
  {navigate}
  {logout}
  {home}
  admin={!!data || setup}
  member={!!member}
  login={showLogin || !!info || setup}
/>
{#if member || data || setup}
  <Confirmation />
  {@render feedback()}
{/if}
{#if member}
  <MemberPage
    info={member}
    refresh={refreshButton}
    security={passwordForm}
    {token}
    {save}
  />
{:else if setup}
  <main class="wrap shell">
    <section class="panel box padded factor-required">
      <h1 tabindex="-1">{t("Enable two-factor authentication")}</h1>
      <p>
        {t(
          "Administrators sign in with a password and an authenticator code. The panel opens after you enable two-factor authentication.",
        )}
      </p>
      <Factor
        {token}
        bind:enabled={twoFactor}
        bind:busy={factorBusy}
        visible
        expanded
      />
      {#if twoFactor}
        <button
          class="primary"
          disabled={factorBusy || !!pending}
          onclick={() => save()}
        >
          {t("Open the panel")}
        </button>
      {/if}
    </section>
  </main>
{:else if !data}
  {#if showLogin}
    <Login notice={signInNotice} back={home} {enter} />
  {:else if !info}
    <Home />
  {/if}
  <PublicInfo page={info} />
{:else}
  <main class={["wrap", "shell", { backwards }]}>
    {#if page !== 0}
      <div class="row heading">
        {#key page}<h1 class="panel" tabindex="-1">{pages[page]}</h1>{/key}
        {@render refreshButton()}
      </div>
    {/if}
    {#if issued}
      {#if page === TEAM}
        {#key issued}<IssuedKey
            secret={issued.value}
            password={issued.password}
            dismiss={() => (issued = undefined)}
          />{/key}
      {:else}
        <button class="primary" onclick={() => navigate(TEAM)}>
          {issued.password ? t("Password ready") : t("Key ready")} · {pages[TEAM]}
        </button>
      {/if}
    {/if}
    {#if page === 0}
      <div class="panel">
        <Overview {data} {navigate} refresh={refreshButton} />
      </div>
    {/if}
    <!-- Retain form controls and drafts across navigation and refreshes. -->
    {#if visited.has(TEAM)}
      <fieldset class="panel" hidden={page !== TEAM} disabled={saving}>
        <Team {data} {save} />
      </fieldset>
    {/if}
    {#if visited.has(PROVIDERS)}
      <fieldset class="panel" hidden={page !== PROVIDERS} disabled={saving}>
        <ChatGPT
          {token}
          accounts={data.chatgpt}
          {save}
          active={page === PROVIDERS}
        />
        <Gemini {token} accounts={data.gemini} {save} />
        <h2>{t("Add provider")}</h2>
        <Resources {token} {data} {save} kind="providers" />
        <h2>{t("Add model")}</h2>
        <p class="hint">
          {t("A model is the name the team uses in requests. It points to a provider and has its own daily limit.")}
        </p>
        <Resources {token} {data} {save} kind="models" />
      </fieldset>
    {/if}
    {#if page === ACTIVITY}
      <div class="panel">
        <h2>{t("Requests over seven days · UTC")}</h2>
        {#each data.usage as day (day.date)}
          <div class="day">
            <span>{day.date}</span><Meter
              label={day.date}
              max={Math.max(1, ...data.usage.map((d) => d.count))}
              value={day.count}
            /><b>{day.count}</b><span>
              {t("Failed")} · {day.errors}
            </span>
          </div>
        {/each}
        <h2>{t("Last 100 requests")}</h2>
        <Logs entries={data.logs} filter />
      </div>
    {/if}
    {#if page === CHAT}
      <section class="panel box padded"><Chat bind:key={chatKey} /></section>
    {/if}
    {#if visited.has(SETTINGS)}
      <fieldset class="panel settings" hidden={page !== SETTINGS} disabled={saving}>
        {@render passwordForm()}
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
            <option value="system">{t("System")}</option><option value="light">
              {t("Light")}
            </option><option value="dark">{t("Dark")}</option>
          </select>
        </label>
        <details class="records">
          <summary><h2>{t("Data")}</h2></summary>
          <p class="hint">
            {t("Every key, model, provider and team in one table, for search and bulk checks.")}
          </p>
          <Records {data} {save} />
        </details>
      </fieldset>
    {/if}
  </main>
{/if}
