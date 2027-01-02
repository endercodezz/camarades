<script lang="ts">
  import { t, switchLanguage, locale } from "./i18n.svelte";
  import { indicator } from "./motion";
  import type { createThemeStore } from "./theme.svelte";
  import Icon from "./Icon.svelte";
  import Mark from "./Mark.svelte";

  let {
    theme,
    pages,
    page,
    navigate,
    logout,
    admin,
    member,
    login,
    home,
  }: {
    theme: ReturnType<typeof createThemeStore>;
    pages: string[];
    page: number;
    navigate: (index: number) => void;
    logout: () => void;
    admin: boolean;
    member: boolean;
    login: boolean;
    home: () => void;
  } = $props();
  const links = $derived(
    member
      ? [
          ["top", t("Overview")],
          ["models", t("Shared models")],
          ["keys", t("My API keys")],
          ["connect", t("Connect a client")],
          ["chat", t("Test chat")],
          ["share", t("Share access")],
          ["security", t("Settings")],
        ]
      : [
          ["top", t("Overview")],
          ["access", t("Access")],
          ["connect", t("Connect a client")],
        ],
  );
  let hash = $state(location.hash);
  const active = $derived(
    admin
      ? page
      : Math.max(
          0,
          links.findIndex(([id]) => hash === "#" + id),
        ),
  );
</script>

<svelte:window onhashchange={() => (hash = location.hash)} />

<header class="topbar">
  <div class="wrap bar">
    <a
      class="brand"
      href="#top"
      onclick={(e) => {
        if (admin || login) {
          e.preventDefault();
          if (admin) navigate(0);
          else home();
          window.scrollTo(0, 0);
        }
      }}
    >
      <div class="mark"><Mark /></div>
      Camarades
    </a>
    {#if !login}
      {#key admin}
        <nav {@attach (nav) => indicator(nav, active)}>
          {#if admin}
            {#each pages as label, i}
              <button
                aria-current={page === i ? "page" : undefined}
                onclick={() => navigate(i)}
              >
                {label}
              </button>
            {/each}
          {:else}
            {#each links as [id, label], i}
              <a
                href={"#" + id}
                aria-current={active === i ? "location" : undefined}
              >
                {label}
              </a>
            {/each}
          {/if}
        </nav>
      {/key}
    {/if}
    <div class="tools">
      <div class={["languages", { ru: locale.code === "ru" }]}>
        {#each ["en", "ru"] as code}
          <button
            type="button"
            aria-label={code === "ru" ? "Русский" : "English"}
            aria-pressed={locale.code === code}
            onclick={() => {
              if (locale.code !== code) switchLanguage();
            }}
          >
            {code.toUpperCase()}
          </button>
        {/each}
      </div>
      <button
        class="square"
        title={t(theme.theme === "dark" ? "Switch to light theme" : "Switch to dark theme")}
        aria-label={t(theme.theme === "dark" ? "Switch to light theme" : "Switch to dark theme")}
        onclick={() => theme.set(theme.theme === "dark" ? "light" : "dark")}
      >
        {#key theme.theme}<Icon
            name={theme.theme === "dark" ? "sun" : "moon"}
            size={16}
          />{/key}
      </button>
      {#if admin || member}
        <button
          class="logout"
          onclick={logout}
          aria-label={t("Sign out")}
          title={t("Sign out")}
        >
          <Icon name="logout" size={16} /><span>{t("Sign out")}</span>
        </button>
      {:else if !login}
        <a class="button primary" href="#login">{t("Sign in")}</a>
      {/if}
    </div>
  </div>
</header>
