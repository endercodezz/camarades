<script lang="ts">
  import { t } from "./i18n.svelte";
  import CodeBlock from "./CodeBlock.svelte";
  import Icon from "./Icon.svelte";
  import Mark from "./Mark.svelte";
  // The public page answers in order: what Camarades is, how to get access,
  // how to connect a client and what to do when a request fails.
  const clients = ["OpenCode", "Claude Code", "OpenAI SDK"];
  const providers = ["OpenAI", "Anthropic", "Gemini", "DeepSeek", "Mistral"];
  const steps = [
    [
      "Ask for an account",
      "Your team administrator creates it and gives you a one-time password.",
    ],
    [
      "Sign in and change the password",
      "Use the one-time password, then set your own in Settings.",
    ],
    [
      "Get a personal API key",
      "The administrator issues it. The key is shown once, so save it right away.",
    ],
  ] as const;
  const windows = navigator.userAgent.includes("Windows");
  const origin = location.origin;
  const claude = [
    ["ANTHROPIC_BASE_URL", `"${origin}"`],
    ["ANTHROPIC_AUTH_TOKEN", `"$${windows ? "env:" : ""}CAMARADES_API_KEY"`],
    ["ANTHROPIC_MODEL", '"MODEL"'],
    ["ANTHROPIC_DEFAULT_HAIKU_MODEL", '"MODEL"'],
    ["CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS", '"1"'],
  ]
    .map(([name, value]) =>
      windows ? `$env:${name} = ${value}` : `export ${name}=${value}`,
    )
    .concat("claude")
    .join("\n");
  const sdk = `import os
from openai import OpenAI

client = OpenAI(
    base_url="${origin}/v1",
    api_key=os.environ["CAMARADES_API_KEY"],
)`;
  let client = $state(0);
  // Row centres of a column with n equal rows, on a 100-unit scale.
  const centre = (i: number, n: number) => ((i + 0.5) / n) * 100;
</script>

<main class="wrap home">
  <div class="hero">
    <section class="intro">
      <h1>{t("One key for all your team’s models")}</h1>
      <p>
        {t(
          "Camarades connects your coding tools to the models your administrator has chosen. No separate account with each provider.",
        )}
      </p>
      <div class="actions">
        <a class="button primary" href="#login">
          <Icon name="login" size={16} />{t("Sign in to the dashboard")}
        </a>
        <a class="button" href="#access">{t("I don’t have an account yet")}</a>
      </div>
    </section>

    <section class="route" aria-label={t("How it works")}>
      <h2 class="from">{t("Your tool")}</h2>
      <h2 class="via">{t("Your key")}</h2>
      <h2 class="to">{t("Team models")}</h2>
      <ul class="clients">
        {#each clients as name, i}
          <li>
            <a
              href="#connect"
              class={{ current: client === i }}
              onclick={() => (client = i)}
            >
              {name}
            </a>
          </li>
        {/each}
      </ul>
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
        {#each clients as _, i}
          <path
            class={{ current: client === i }}
            d="M0 {centre(i, clients.length)}C55 {centre(
              i,
              clients.length,
            )} 45 50 100 50"
          />
        {/each}
      </svg>
      <div class="gate"><Mark /></div>
      <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
        {#each providers as _, i}
          <path
            class="current out"
            d="M0 50C55 50 45 {centre(i, providers.length)} 100 {centre(
              i,
              providers.length,
            )}"
          />
        {/each}
      </svg>
      <ul class="providers">
        {#each providers as name}<li><span>{name}</span></li>{/each}
      </ul>
      <p>
        {t(
          "These are examples. Your administrator decides which models are available.",
        )}
      </p>
    </section>
  </div>

  <section id="access">
    <h2>{t("How do I get access?")}</h2>
    <ol>
      {#each steps as [title, description]}
        <li>
          <h3>{t(title)}</h3>
          <p>{t(description)}</p>
        </li>
      {/each}
    </ol>
    <p class="admin">
      {t(
        "Setting up the gateway? Sign in as an administrator: the overview shows what to do first.",
      )}
    </p>
  </section>

  <div class="pair">
    <section id="connect">
      <h2>{t("Connect a client")}</h2>
      <div class="choice" role="group" aria-label={t("Client")}>
        {#each clients as name, i}
          <button
            type="button"
            aria-pressed={client === i}
            onclick={() => (client = i)}
          >
            {name}
          </button>
        {/each}
      </div>
      <div class="setup-steps">
        {#if client === 0}
          <p>
            {t(
              "Sign in, press “Connect OpenCode” and run the command you get. All models of your key appear in OpenCode.",
            )}
          </p>
          <a class="button" href="#login">
            <Icon name="login" size={16} />{t("Sign in")}
          </a>
        {:else}
          <p>
            {t(
              "Put your key in the CAMARADES_API_KEY environment variable. Replace MODEL with a model name from the dashboard.",
            )}
          </p>
          {#if client === 1}
            <CodeBlock title={windows ? "PowerShell" : "Shell"} text={claude} />
          {:else}
            <CodeBlock title={t("Client base URL")} text={origin + "/v1"} />
            <CodeBlock title="Python" text={sdk} />
          {/if}
        {/if}
      </div>
    </section>

    <section class="help">
      <h2>{t("Common questions")}</h2>
      <details>
        <summary>{t("Why was my request declined?")}</summary>
        <p>
          {t(
            "A request passes only while the team, the model and the key all have requests left. Limits reset at 00:00 UTC.",
          )}
          {t(
            "These limits apply inside Camarades. Providers may have separate limits.",
          )}
        </p>
      </details>
      <details>
        <summary>{t("I lost my key or someone else saw it")}</summary>
        <p>
          {t(
            "Ask the administrator to disable the old key and issue a new one. A key cannot be shown again.",
          )}
        </p>
      </details>
      <details>
        <summary>{t("Does Camarades store my prompts?")}</summary>
        <p>
          {t(
            "No. The log keeps the model, time and status, but not prompts or responses. The model provider does receive your request.",
          )}
          <a href="#privacy">{t("Details")}</a>
        </p>
      </details>
    </section>
  </div>
</main>

<style>
  h1 {
    font-size: clamp(30px, 4.2vw, 64px);
    line-height: 1.08;
    letter-spacing: -0.03em;
    max-width: 20ch;
    text-wrap: balance;
  }
  h2 {
    font-size: 24px;
    text-wrap: balance;
  }
  .intro {
    padding-top: clamp(8px, 2vw, 24px);
  }
  .intro p {
    margin: 16px 0 24px;
    max-width: 64ch;
    font-size: 17px;
    color: var(--muted);
    text-wrap: pretty;
  }
  .intro .button {
    min-height: 40px;
    padding: 9px 16px;
  }

  /* The route of a request: tool, personal key, model. */
  .route {
    display: grid;
    grid-template-columns: auto minmax(20px, 1fr) auto minmax(20px, 1fr) auto;
    align-items: center;
    row-gap: 12px;
    margin-top: 40px;
    padding: 24px clamp(12px, 3vw, 32px) 16px;
    border: var(--border);
    border-radius: 12px;
    background: var(--subtle);
  }
  .route h2 {
    margin: 0;
    font-size: 13px;
    font-weight: 500;
    color: var(--muted);
  }
  .from {
    grid-column: 1;
  }
  .via {
    grid-column: 2 / 5;
    text-align: center;
  }
  .to {
    grid-column: 5;
  }
  .route ul {
    display: grid;
    grid-auto-rows: 1fr;
    align-items: center;
    height: 220px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .route li > * {
    display: block;
    padding: 7px clamp(8px, 1.6vw, 16px);
    border: var(--border);
    border-radius: var(--radius);
    background: var(--bg);
    color: var(--ink);
    font-weight: 500;
    white-space: nowrap;
  }
  .route li a:hover {
    border-color: var(--accent);
    text-decoration: none;
  }
  .route li a.current {
    border-color: var(--accent);
    background: var(--selected);
  }
  .route > svg {
    width: 100%;
    height: 220px;
  }
  path {
    fill: none;
    stroke: var(--line);
    stroke-width: 1.5;
    vector-effect: non-scaling-stroke;
    transition: stroke var(--switch);
  }
  path.current {
    stroke: var(--accent);
  }
  .gate {
    display: grid;
    place-items: center;
    width: clamp(56px, 9vw, 88px);
    aspect-ratio: 1;
    border-radius: 22%;
    background: #0d1117;
    color: #e6edf3;
    outline: 1px solid var(--accent);
    outline-offset: 4px;
  }
  .gate :global(svg) {
    width: 76%;
  }
  .route > p {
    grid-column: 1 / -1;
    font-size: 13px;
    color: var(--muted);
    text-align: center;
  }

  #access,
  #connect,
  .help {
    margin-top: 64px;
  }
  ol {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 32px;
    padding: 0;
    list-style: none;
    counter-reset: step;
  }
  ol li {
    counter-increment: step;
  }
  ol li::before {
    content: counter(step);
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    margin-bottom: 12px;
    border-radius: 50%;
    background: var(--selected);
    color: var(--accent);
    font-weight: 600;
  }
  ol h3 {
    font-size: 16px;
    color: var(--ink);
  }
  ol p,
  .admin {
    color: var(--muted);
  }
  ol p {
    margin-top: 4px;
  }
  .admin {
    margin-top: 24px;
  }
  .choice {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .choice [aria-pressed="true"] {
    border-color: var(--accent);
    background: var(--selected);
  }
  .setup-steps {
    min-height: 120px;
    margin-top: 16px;
  }
  .setup-steps .button {
    margin-top: 16px;
  }

  /* Wide screens: the route sits beside the headline, questions beside setup. */
  @media (min-width: 1000px) {
    .hero,
    .pair {
      display: grid;
      align-items: center;
      gap: clamp(32px, 4vw, 72px);
    }
    .hero {
      grid-template-columns: minmax(0, 5fr) minmax(0, 7fr);
      padding-block: clamp(16px, 3vw, 56px);
    }
    .pair {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      align-items: start;
    }
    .hero .intro {
      padding: 0;
    }
    .hero .route {
      margin: 0;
    }
  }
  @media (min-width: 1400px) {
    .route ul,
    .route > svg {
      height: 290px;
    }
    .route li > * {
      padding-block: 10px;
      font-size: 15px;
    }
  }
  @media (prefers-reduced-motion: no-preference) {
    path.current {
      animation: travel 0.5s var(--ease) backwards;
    }
    path.out {
      animation-delay: 0.35s;
    }
  }
  @keyframes travel {
    from {
      opacity: 0;
    }
  }
  @media (max-width: 767px) {
    .route {
      margin-top: 32px;
      font-size: 13px;
    }
    ol {
      grid-template-columns: minmax(0, 1fr);
      gap: 20px;
    }
    ol li {
      display: grid;
      grid-template-columns: 28px minmax(0, 1fr);
      column-gap: 12px;
    }
    ol li::before {
      grid-row: 1 / 3;
      margin: 0;
    }
    #access,
    #connect,
    .help {
      margin-top: 48px;
    }
  }
</style>
