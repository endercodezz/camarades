<script lang="ts">
  import type { Snippet } from "svelte";
  import type { Snapshot } from "./api";
  import { t, locale } from "./i18n.svelte";
  import Profile from "./Profile.svelte";
  import Quotas from "./Quotas.svelte";
  import Logs from "./Logs.svelte";
  import Icon from "./Icon.svelte";
  let {
    data,
    navigate,
    refresh,
  }: { data: Snapshot; navigate: (page: number) => void; refresh: Snippet } =
    $props();
  const next = $derived(
    !data.providers.length
      ? 1
      : !data.models.length
        ? 2
        : !data.keys.length
          ? 3
          : 0,
  );
  const pendingOffers = $derived(
    data.providers.filter((p) => p.status === "pending").length +
      data.chatgpt.filter((c) => c.status === "pending").length,
  );
  const counters = $derived([
    {
      label: t("Enabled providers"),
      value: data.providers.filter((p) => p.enabled).length,
      page: 1,
    },
    {
      label: t("Available models"),
      value: data.models.filter((m) => m.available).length,
      page: 2,
    },
    {
      label: t("Active keys"),
      value: data.keys.filter((k) => k.enabled).length,
      page: 3,
    },
    { label: t("Teams"), value: data.teams.length, page: 6 },
  ]);
</script>

<div class="layout">
  <Profile name={data.team.name} subtitle={t("Team")}>
    <p>{t("Gateway administration")}</p>
    <p class="version" title={data.release.repository}>
      {t("Version")} {data.release.current}
    </p>
    <button onclick={() => navigate(6)}>
      <Icon name="settings" size={16} />{t("Settings")}
    </button>
    <div class="profile-links">
      <button onclick={() => navigate(4)}>
        <Icon name="usage" size={16} />{t("Usage")}
      </button>
      <button onclick={() => navigate(5)}>
        <Icon name="logs" size={16} />{t("View logs")}
      </button>
      <button onclick={() => navigate(7)}>
        <Icon name="records" size={16} />{t("Data")}
      </button>
    </div>
  </Profile>
  <div class="content">
    {#if pendingOffers}
      <div class="setup row" role="status">
        <div>
          <b>{t("Offers awaiting approval")} · {pendingOffers}</b>
          <p>
            {t(
              "Members offered provider keys or ChatGPT accounts. Check the address before approving: team requests will be sent there.",
            )}
          </p>
        </div>
        <button class="primary" onclick={() => navigate(1)}>
          {t("Providers")}<Icon name="chevron" size={16} />
        </button>
      </div>
    {/if}
    {#if data.release.update}
      <div class="setup row" role="status">
        <div>
          <b>{t("Version available")} {data.release.latest}</b>
          <p>
            {t("Installed")}
            {data.release.current}. {t(
              "Update on the server: sudo sh /opt/camarades/install.sh update. For a source checkout: git pull, then docker compose up -d --build.",
            )}
          </p>
        </div>
        {#if data.release.url}
          <a
            class="button primary"
            href={data.release.url}
            target="_blank"
            rel="noopener noreferrer"
          >
            {t("Release notes")}<Icon name="chevron" size={16} />
          </a>
        {/if}
      </div>
    {/if}
    <section class="box">
      <div class="box-title">
        <code>Camarades / <b>{t("Overview")}</b></code>{@render refresh()}
      </div>
      <div class="prose">
        <div class="row">
          <b>{t("Team requests today")}</b><strong>
            {data.team.used.toLocaleString(locale.code)} / {data.team.daily.toLocaleString(
              locale.code,
            )}
          </strong>
        </div>
        <p>{t("Gateway requests today. Shared limits reset at 00:00 UTC.")}</p>
      </div>
    </section>
    <div class="stats links">
      {#each counters as c}
        <button onclick={() => navigate(c.page)}>
          <b>{c.value}</b><span>{c.label}</span>
        </button>
      {/each}
    </div>
    {#if next}
      <div class="setup row">
        <div>
          <b>
            {[
              t("Connect a provider"),
              t("Publish a model"),
              t("Issue a personal key"),
            ][next - 1]}
          </b>
          <p>
            {[
              t("Use an authorized API key and its HTTPS endpoint."),
              t("Use the exact model ID from your provider."),
              t("Create a key for each team member."),
            ][next - 1]}
          </p>
        </div>
        <button class="primary" onclick={() => navigate(next)}>
          {[t("Providers"), t("Models"), t("API Keys")][next - 1]}<Icon
            name="chevron"
            size={16}
          />
        </button>
      </div>
    {/if}
    <h2>{t("Limits")} · {data.team.name}</h2>
    <Quotas
      team={data.team}
      models={data.models.filter((m) => m.team === 1 && m.available)}
      keys={data.keys.filter((k) => k.team === 1 && k.enabled)}
    />
    <div class="row section-heading">
      <h2>{t("Recent requests")}</h2>
      <button onclick={() => navigate(5)}>{t("View logs")}</button>
    </div>
    <Logs entries={data.logs.slice(0, 6)} />
  </div>
</div>
