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
          ["limits", t("Limits")],
          ["how", t("How it works")],
          ["access", t("Access")],
        ],
  );
  const themes = ["system", "light", "dark"] as const;
  let hash = $state(location.hash);
  let menu = $state(false);
  let menuRoot: HTMLDivElement;
  let trigger: HTMLButtonElement;
  const active = $derived(
    admin
      ? page
      : Math.max(
          0,
          links.findIndex(([id]) => hash === "#" + id),
        ),
  );
  function closeMenu() {
    menu = false;
    trigger.focus();
  }
  function outside(e: Event) {
    if (menu && !menuRoot.contains(e.target as Node)) menu = false;
  }
</script>

<svelte:window
  onhashchange={() => (hash = location.hash)}
  onpointerdown={outside}
  onfocusin={outside}
  onkeydown={(e) => {
    if (menu && e.key === "Escape") closeMenu();
  }}
/>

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
      <div class="theme" bind:this={menuRoot}>
        <button
          class="square"
          bind:this={trigger}
          title={t("Switch theme")}
          aria-label={t("Switch theme")}
          aria-expanded={menu}
          onclick={() => (menu = !menu)}
        >
          {#key theme.resolved}<Icon
              name={theme.resolved === "dark" ? "sun" : "moon"}
              size={16}
            />{/key}
        </button>
        {#if menu}
          <div class="menu" role="group" aria-label={t("Color scheme")}>
            {#each themes as option, i}
              <button
                aria-pressed={option === theme.theme}
                onclick={() => {
                  theme.set(option);
                  closeMenu();
                }}
              >
                <Icon name={["desktop", "sun", "moon"][i]} size={16} />
                {[t("System"), t("Light"), t("Dark")][i]}
                {#if option === theme.theme}<Icon name="check" size={16} />{/if}
              </button>
            {/each}
          </div>
        {/if}
      </div>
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
