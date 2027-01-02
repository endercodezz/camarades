<script lang="ts">
  import type { Snippet } from "svelte";
  import type { Snapshot } from "./api";
  import { t, locale } from "./i18n.svelte";
  import Profile from "./Profile.svelte";
  import Quotas from "./Quotas.svelte";
  import Logs from "./Logs.svelte";
  import Icon from "./Icon.svelte";
  import {
    connectionStatus,
    messages,
    modelStatus,
    usable,
  } from "./diagnostics";
  let {
    data,
    navigate,
    refresh,
  }: { data: Snapshot; navigate: (page: number) => void; refresh: Snippet } =
    $props();
  // Page numbers follow the navigation in App.svelte.
  const TEAM = 1,
    PROVIDERS = 2,
    ACTIVITY = 3,
    CHAT = 4,
    SETTINGS = 5;
  // The first launch checklist mirrors `camarades doctor`.
  const steps = $derived([
    {
      done: data.providers.some((p) => p.enabled && p.status === "approved"),
      title: t("Connect a provider"),
      hint: t("Use an authorized API key and its HTTPS endpoint."),
      page: PROVIDERS,
    },
    {
      done: data.models.some((m) => m.available),
      title: t("Publish a model"),
      hint: t("Use the exact model ID from your provider."),
      page: PROVIDERS,
    },
    {
      done: data.accounts.some((a) => a.role === "user" && a.enabled),
      title: t("Add a team member"),
      hint: t("The new member gets a one-time random password."),
      page: TEAM,
    },
    {
      done: data.keys.some((k) => k.enabled),
      title: t("Issue a personal key"),
      hint: t("Create a key for each team member."),
      page: TEAM,
    },
    {
      done: data.logs.some((l) => l.status !== null && l.status < 400),
      title: t("Send a test request"),
      hint: t(
        "Paste a personal key into the test chat to check the whole route.",
      ),
      page: CHAT,
    },
  ]);
  const next = $derived(steps.findIndex((s) => !s.done));
  const pendingOffers = $derived(
    data.providers.filter((p) => p.status === "pending").length +
      data.gemini.filter((c) => c.status === "pending").length +
      data.chatgpt.filter((c) => c.status === "pending").length,
  );
  // What needs the administrator's attention now, most serious first.
  const modelStates = $derived(data.models.map((m) => modelStatus(data, m)));
  const problems = $derived.by(() => {
    const list: { name: string; text: string; page: number }[] = [];
    const add = (name: string, text: string, page = PROVIDERS) =>
      list.push({ name, text, page });
    const accounts = [
      ...data.providers,
      ...data.chatgpt,
      ...data.gemini,
    ].filter((p) => p.enabled && p.status === "approved");
    for (const p of accounts) {
      const { reason } = connectionStatus(p);
      if (p.moved) add(p.name, t("the owner moved to another team"));
      else if (reason !== "ok" && reason !== "unknown")
        add(p.name, t(messages[reason][0]));
    }
    for (const [i, m] of data.models.entries()) {
      if (!m.enabled) continue;
      const state = modelStates[i];
      if (!usable(state))
        add(
          m.name,
          t(messages[state.reason][0]),
          ["teamQuota", "modelQuota", "keyQuota", "noKey"].includes(
            state.reason,
          )
            ? TEAM
            : PROVIDERS,
        );
    }
    for (const k of data.keys)
      if (k.enabled && k.models?.length === 0)
        add(k.name, t("the key has no models"), TEAM);
    return list;
  });
  const counters = $derived([
    {
      label: t("Enabled providers"),
      value: data.providers.filter((p) => p.enabled).length,
      page: PROVIDERS,
    },
    {
      label: t("Available models"),
      value: modelStates.filter(usable).length,
      page: PROVIDERS,
    },
    {
      label: t("Active keys"),
      value: data.keys.filter((k) => k.enabled).length,
      page: TEAM,
    },
    { label: t("Members"), value: data.accounts.length, page: TEAM },
  ]);
</script>

<div class="layout">
  <Profile name={data.team.name} subtitle={t("Team")}>
    <p>{t("Gateway administration")}</p>
    <p class="version" title={data.release.repository}>
      {t("Version")}
      {data.release.current}
    </p>
    <button onclick={() => navigate(TEAM)}>
      <Icon name="team" size={16} />{t("Team")}
    </button>
    <div class="profile-links">
      <button onclick={() => navigate(ACTIVITY)}>
        <Icon name="usage" size={16} />{t("Activity")}
      </button>
      <button onclick={() => navigate(SETTINGS)}>
        <Icon name="settings" size={16} />{t("Settings")}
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
              "Members offered provider keys or accounts. Check the destination before approving.",
            )}
          </p>
        </div>
        <button class="primary" onclick={() => navigate(PROVIDERS)}>
          {t("Providers and models")}<Icon name="chevron" size={16} />
        </button>
      </div>
    {/if}
    {#if problems.length}
      <section class="box problems" aria-labelledby="problems">
        <div class="box-title">
          <b id="problems">{t("Needs attention")}</b>
          <span class="badge">{problems.length}</span>
        </div>
        <ul>
          {#each problems.slice(0, 6) as p}
            <li>
              <span><b>{p.name}</b>: {p.text}</span>
              <button onclick={() => navigate(p.page)}>
                {t("Open")}<Icon name="chevron" size={16} />
              </button>
            </li>
          {/each}
        </ul>
      </section>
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
            {data.team.used.toLocaleString(locale.code)} / {data.team.daily?.toLocaleString(
              locale.code,
            ) ?? "∞"}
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
    {#if next >= 0}
      <section class="box checklist" aria-labelledby="checklist">
        <div class="box-title">
          <b id="checklist">{t("First launch")}</b>
          <span class="badge">
            {steps.filter((s) => s.done).length} / {steps.length}
          </span>
        </div>
        <ol>
          {#each steps as step, i}
            <li class={{ done: step.done, current: i === next }}>
              <span class="mark" aria-hidden="true">
                {#if step.done}<Icon name="check" size={14} />{:else}{i +
                    1}{/if}
              </span>
              <div>
                <b>{step.title}</b>
                <span class="visually-hidden">
                  · {step.done ? t("Done") : t("To do")}
                </span>
                {#if !step.done}<p>{step.hint}</p>{/if}
              </div>
              {#if !step.done}
                <button
                  class={{ primary: i === next }}
                  onclick={() => navigate(step.page)}
                >
                  {t("Open")}<Icon name="chevron" size={16} />
                </button>
              {/if}
            </li>
          {/each}
        </ol>
      </section>
    {/if}
    <h2>{t("Limits")} · {data.team.name}</h2>
    <p class="hint">
      {t(
        "A request passes only while the team, the model and the key all have requests left. Limits reset at 00:00 UTC.",
      )}
    </p>
    <Quotas
      team={data.team}
      models={data.models.filter((m) => m.team === 1 && m.available)}
      keys={data.keys.filter((k) => k.team === 1 && k.enabled)}
    />
    <div class="row section-heading">
      <h2>{t("Recent requests")}</h2>
      <button onclick={() => navigate(ACTIVITY)}>{t("View logs")}</button>
    </div>
    <Logs entries={data.logs.slice(0, 6)} />
  </div>
</div>

<style>
  .problems {
    margin-bottom: 16px;
  }
  .problems ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .problems li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 8px 16px;
    overflow-wrap: anywhere;
  }
  .problems li + li {
    border-top: var(--border);
  }
  .checklist ol {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .checklist li {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 16px;
  }
  .checklist li + li {
    border-top: var(--border);
  }
  .checklist li > div {
    flex: 1;
    min-width: 0;
  }
  .checklist p {
    margin: 2px 0 0;
    color: var(--muted);
  }
  .mark {
    display: grid;
    place-items: center;
    flex: none;
    width: 24px;
    height: 24px;
    border: var(--border);
    border-radius: 50%;
    font-size: 12px;
  }
  .done .mark {
    color: var(--positive);
    border-color: currentColor;
  }
  .done b {
    color: var(--muted);
    font-weight: 400;
  }
  .current .mark {
    border-color: var(--accent);
    color: var(--accent);
  }
  @media (max-width: 480px) {
    .checklist li {
      flex-wrap: wrap;
    }
  }
</style>
