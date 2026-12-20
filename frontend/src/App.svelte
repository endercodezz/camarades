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
  import Factor from "./lib/Factor.svelte";
  import Records from "./lib/Records.svelte";
  import Logs from "./lib/Logs.svelte";
  import Resources from "./lib/Resources.svelte";
  import Teams from "./lib/Teams.svelte";
  import MemberPage from "./lib/Member.svelte";
  import { request, RequestError, type Snapshot, type Member } from "./lib/api";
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
  let chatKey = $state("");
  let page = $state<number>(0);
  let token = $state(""),
    error = $state(""),
    issued = $state<{ value: string; page: 3 | 6 }>();
  const kinds = ["providers", "models", "keys"] as const;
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
    if (page === issued?.page) issued = undefined;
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
          issued = { value: result.key, page: 3 };
          chatKey = result.key;
        }
        if (result?.password) issued = { value: result.password, page: 6 };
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
    visible={!!member || page === 6}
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
    <section class="panel box factor-required">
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
      {#if page === issued.page}
        {#key issued}<IssuedKey
            secret={issued.value}
            password={issued.page === 6}
            dismiss={() => (issued = undefined)}
          />{/key}
      {:else}
        <button class="primary" onclick={() => navigate(issued!.page)}>
          {issued.page === 6 ? t("Password ready") : t("Key ready")} · {pages[
            issued.page
          ]}
        </button>
      {/if}
    {/if}
    {#if page === 0}
      <div class="panel">
        <Overview {data} {navigate} refresh={refreshButton} />
      </div>
    {/if}
    <!-- Retain form controls and drafts across navigation and refreshes. -->
    {#each kinds as kind, i}
      {#if visited.has(i + 1)}
        <fieldset class="panel" hidden={page !== i + 1} disabled={saving}>
          {#if kind === "providers"}
            <ChatGPT
              {token}
              accounts={data.chatgpt}
              {save}
              active={page === 1}
            />
          {/if}
          <h2>{[t("Add provider"), t("Add model"), t("Issue key")][i]}</h2>
          <Resources {data} {save} {kind} />
        </fieldset>
      {/if}
    {/each}
    {#if page === 4}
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
        <h2>{t("Team limits")}</h2>
        {#each data.teams as g (g.id)}<div class="day">
            <b>{g.name}</b><Meter
              label={g.name}
              max={g.daily}
              value={g.used}
            /><span>{g.used} / {g.daily}</span>
          </div>{/each}
        <h2>{t("Personal limits today")}</h2>
        {#each data.keys as k (k.id)}<div class="day">
            <span>{k.name} · {k.id}</span><Meter
              label={k.name}
              max={k.daily}
              value={k.used}
            /><b>{k.used} / {k.daily}</b>
          </div>{:else}<p>{t("No keys issued.")}</p>{/each}
      </div>
    {:else if page === 5}
      <div class="panel">
        <h2>{t("Last 100 requests")}</h2>
        <Logs entries={data.logs} filter />
      </div>
    {/if}
    {#if page === 8}
      <section class="panel box"><Chat bind:key={chatKey} /></section>
    {/if}
    {#if visited.has(7)}
      <fieldset class="panel" hidden={page !== 7} disabled={saving}>
        <Records {data} {save} />
      </fieldset>
    {/if}
    {#if visited.has(6)}
      <fieldset class="panel settings" hidden={page !== 6} disabled={saving}>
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
            <option value="system">{t("System")}</option><option value="light">
              {t("Light")}
            </option><option value="dark">{t("Dark")}</option>
          </select>
        </label>
      </fieldset>
    {/if}
  </main>
{/if}
