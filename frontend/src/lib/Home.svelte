<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import Meter from "./Meter.svelte";
  import Profile from "./Profile.svelte";

  const quotas = [
    { label: "Team", icon: "team", left: 20 },
    { label: "Model", icon: "proxy", left: 8 },
    { label: "API key", icon: "key", left: 50 },
  ] as const;
  const available = Math.min(...quotas.map((q) => q.left));
  const steps = [
    [
      "provider",
      "Connect a provider",
      "The administrator adds the provider’s API address and key to Camarades.",
    ],
    [
      "proxy",
      "Share a model",
      "The administrator chooses a model for the team and sets daily request limits.",
    ],
    [
      "key",
      "Send a request",
      "Use the gateway address and your personal key in your usual API client.",
    ],
  ] as const;
</script>

<main class="wrap layout home">
  <Profile name="Camarades" subtitle={t("Private API gateway")}>
    <p>{t("One gateway for all")} {t("your team’s AI models")}.</p>
    <a class="button primary" href="#login">
      <Icon name="login" size={16} />{t("Sign in to the dashboard")}
    </a>
    <div class="profile-links">
      <a href="#how"><Icon name="logs" size={16} />{t("How it works")}</a>
      <a href="#access">
        <Icon name="team" size={16} />{t("How do I get access?")}
      </a>
    </div>
  </Profile>
  <div class="content">
    <section class="box readme">
      <div class="box-title"><code>Camarades / <b>README.md</b></code></div>
      <div class="prose">
        <p>
          {t(
            "Your administrator connects AI providers and sets limits. Each team member gets a personal API key to use the models.",
          )}
        </p>
        <p>
          {t(
            "Use the gateway address and your personal key in your usual API client.",
          )}
          {t(
            "These limits apply inside Camarades. Providers may have separate limits.",
          )}
        </p>
      </div>
    </section>
    <div class="stats">
      {#each [["1", t("gateway for the team")], ["2", t("roles")], ["3", t("daily limits")], ["00:00", t("daily reset · UTC")]] as [number, label]}
        <div><b>{number}</b><span>{label}</span></div>
      {/each}
    </div>
    <section id="limits">
      <h2>{t("Limits")}</h2>
      <div class="box featured">
        <div class="box-title">
          <Icon name="usage" size={16} />
          <h3>{t("Requests left today")}</h3>
          <span class="badge">{t("Demo")}</span>
        </div>
        <div class="example">
          <div class="scales">
            {#each quotas as q}
              <div>
                <div class="row">
                  <Icon name={q.icon} size={16} />{t(q.label)}<b>{q.left}</b>
                </div>
                <Meter label={t(q.label)} value={q.left} max={60} />
              </div>
            {/each}
          </div>
          <div class="result">
            <Icon name="bolt" size={20} />
            <strong>
              {t("Up to {count} requests to this model right now").replace(
                "{count}",
                String(available),
              )}
            </strong>
            <small>{t("The smallest remaining limit applies.")}</small>
          </div>
        </div>
      </div>
    </section>
    <section id="how">
      <h2>{t("How it works")}</h2>
      <ol class="box steps">
        {#each steps as [icon, title, description]}
          <li>
            <Icon name={icon} size={16} />
            <div>
              <b>{t(title)}</b>
              <p>{t(description)}</p>
            </div>
          </li>
        {/each}
      </ol>
    </section>
    <footer id="access">
      <h2>{t("How do I get access?")}</h2>
      <p>
        {t(
          "Ask your team administrator for an account and a personal API key.",
        )}
      </p>
      <a href="#login" class="button">{t("Sign in")}</a>
    </footer>
  </div>
</main>
