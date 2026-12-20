<script lang="ts">
  import { onMount } from "svelte";
  import { t, message } from "./i18n.svelte";
  import { request, type Member, type Snapshot } from "./api";
  import Icon from "./Icon.svelte";
  import { appear } from "./motion";

  let {
    notice,
    back,
    enter,
  }: {
    notice: "" | "password" | "expired";
    back: () => void;
    enter: (
      token: string,
      twoFactor: boolean,
      data?: Snapshot,
      member?: Member,
    ) => void;
  } = $props();

  let form: HTMLFormElement;
  let username = $state(""),
    password = $state(""),
    code = $state("");
  let busy = $state(false),
    error = $state("");
  let closed = false;

  function focusInput() {
    form?.querySelector("input")?.focus();
  }

  onMount(() => {
    focusInput();
    return () => {
      closed = true;
    };
  });

  async function login() {
    if (busy) return;
    busy = true;
    error = "";
    let session = "";
    try {
      const auth = await request<{
        token: string;
        role: string;
        twoFactor: boolean;
      }>("", "/auth/login", "POST", {
        name: username,
        password,
        code: code.trim(),
      });
      session = auth.token;
      if (closed) return;
      const member =
        auth.role === "user"
          ? await request<Member>(session, "/me")
          : undefined;
      // An administrator without 2FA is sent to its setup before the panel.
      const data =
        auth.role === "admin" && auth.twoFactor
          ? await request<Snapshot>(session)
          : undefined;
      if (!data && !member && auth.role !== "admin")
        throw new Error("Request failed");
      if (closed) return;
      enter(session, auth.twoFactor, data, member);
      session = "";
    } catch (e) {
      error = e instanceof Error ? e.message : "Network";
    } finally {
      // A user may return home while the session or its first snapshot is in flight.
      if (session)
        void request(session, "/auth/logout", "POST").catch(() => {});
      busy = false;
    }
  }
</script>

<main class="login">
  <h1>{t("Gateway sign-in")}</h1>
  <form
    bind:this={form}
    onsubmit={(e) => {
      e.preventDefault();
      login();
    }}
  >
    {#if notice}<p role="status">
        {notice === "password"
          ? t("Password changed. Sign in again.")
          : t("Your session ended after inactivity. Sign in again.")}
      </p>{/if}
    <fieldset disabled={busy} oninput={() => (error = "")}>
      <label>
        {t("Username")}<input
          required
          autocomplete="username"
          aria-invalid={error === "Invalid login or password"}
          bind:value={username}
        />
      </label>
      <label>
        {t("Password")}<input
          type="password"
          required
          autocomplete="current-password"
          aria-invalid={!!error}
          bind:value={password}
        />
      </label>
      <label>
        {t("Authenticator or backup code (if enabled)")}<input
          autocomplete="one-time-code"
          bind:value={code}
        />
      </label>
    </fieldset>
    {#if error}<p role="alert" in:appear>{message(error)}</p>{/if}
    <button class="primary" disabled={busy}>
      {busy ? t("Connecting…") : t("Sign in")}
    </button>
  </form>
  <a
    class="back"
    href="/"
    onclick={(event) => {
      event.preventDefault();
      back();
    }}
  >
    <Icon name="arrow" size={16} />{t("Back to home")}
  </a>
</main>
