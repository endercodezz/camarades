<script lang="ts">
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";
  import Profile from "./Profile.svelte";
  import Connect from "./Connect.svelte";
  // The public page answers in order: what Camarades is, how to get access,
  // how to connect a client and where to sign in.
  const steps = [
    [
      "team",
      "Ask for an account",
      "Your team administrator creates it and gives you a one-time password.",
    ],
    [
      "login",
      "Sign in",
      "Sign in to the dashboard and change the password in Settings.",
    ],
    [
      "key",
      "Get a personal API key",
      "The administrator issues it. The key is shown once, so save it right away.",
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
      <a href="#access">
        <Icon name="team" size={16} />{t("How do I get access?")}
      </a>
      <a href="#connect">
        <Icon name="key" size={16} />{t("Connect a client")}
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
            "A request passes only while the team, the model and the key all have requests left. Limits reset at 00:00 UTC.",
          )}
          {t(
            "These limits apply inside Camarades. Providers may have separate limits.",
          )}
        </p>
      </div>
    </section>
    <section id="access">
      <h2>{t("How do I get access?")}</h2>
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
    <Connect />
    <footer>
      <p>{t("Already have an account?")}</p>
      <a href="#login" class="button primary">
        <Icon name="login" size={16} />{t("Sign in")}
      </a>
    </footer>
  </div>
</main>

<style>
  #access,
  .content > :global(#connect),
  footer {
    margin-top: 40px;
  }
  footer {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    border-top: var(--border);
    padding-top: 24px;
  }
  footer p {
    margin: 0;
    color: var(--muted);
  }
</style>
