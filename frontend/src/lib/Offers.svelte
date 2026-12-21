<script lang="ts">
  import type { Member, OfferStatus } from "./api";
  import { t } from "./i18n.svelte";
  import { confirmAction } from "./Confirmation.svelte";
  import ChatGPT from "./ChatGPT.svelte";
  import Gemini from "./Gemini.svelte";
  import ProviderFields from "./ProviderFields.svelte";
  import ReplaceKey from "./ReplaceKey.svelte";

  let {
    info,
    token,
    save,
  }: {
    info: Member;
    token: string;
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
  } = $props();
  let keyConsent = $state(false),
    name = $state(""),
    protocol = $state("openai"),
    base = $state(""),
    secret = $state(""),
    modelIDs = $state(""),
    replacing = $state<number>();

  function pick(id: string) {
    const ids = modelIDs.split(/[\s,]+/).filter(Boolean);
    if (!ids.includes(id)) modelIDs = [...ids, id].join(", ");
  }

  async function offer(
    event: SubmitEvent & { currentTarget: HTMLFormElement },
  ) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    const models = String(data.get("models"))
      .split(/[\s,]+/)
      .filter(Boolean);
    if (
      await save("/me/providers", "POST", {
        name,
        base,
        protocol,
        secret,
        models,
        consent: keyConsent,
      })
    ) {
      form.reset();
      name = base = secret = modelIDs = "";
      keyConsent = false;
    }
  }
  const label = (status: OfferStatus, moved: boolean) =>
    moved
      ? t("Not used: you moved to another team")
      : status === "pending"
        ? t("Awaiting approval")
        : status === "rejected"
          ? t("Rejected")
          : t("Approved");
  async function withdraw(
    kind: "providers" | "chatgpt" | "gemini",
    id: number,
    name: string,
  ) {
    if (await confirmAction(t("Withdraw") + " " + name + "?"))
      await save("/me/" + kind + "/" + id, "DELETE");
  }
</script>

<section id="share">
  <h2>{t("Share access")}</h2>
  <p>
    {t(
      "Offer your own provider key, ChatGPT or Gemini account to your team. An administrator approves each offer before teammates can use it. You can withdraw it at any time.",
    )}
  </p>

  <h3>{t("Provider API key")}</h3>
  <p class="notice">
    {t(
      "After approval, requests from your team to these models use your key and are billed to your provider account. Nobody, including administrators, can see the key. Make sure the provider’s terms allow team use.",
    )}
  </p>
  <form class="inline offer" onsubmit={offer}>
    <ProviderFields
      {token}
      {pick}
      resetModels={() => (modelIDs = "")}
      bind:name
      bind:consent={keyConsent}
      bind:protocol
      bind:base
      bind:secret
    />
    <label>
      {t("Model IDs, comma-separated")}<input
        name="models"
        bind:value={modelIDs}
        required
        placeholder="gpt-5, gpt-5-mini"
      />
    </label>
    <button class="primary" disabled={!keyConsent}>{t("Offer key")}</button>
  </form>

  <h3>{t("ChatGPT account")}</h3>
  <p class="notice warning" role="note">
    {t(
      "Sharing a ChatGPT account with other people may violate OpenAI’s terms of use. OpenAI can limit or permanently ban the account. Your teammates’ requests will spend your subscription limits. You share the account at your own risk.",
    )}
  </p>
  <ChatGPT {token} active accounts={[]} {save} endpoint="/me/chatgpt/" />

  <Gemini {token} {save} />

  {#if info.offers.providers.length || info.offers.chatgpt.length || info.offers.gemini.length}
    <h3>{t("My offers")}</h3>
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th>{t("Name")}</th><th>{t("Details")}</th><th>
              {t("Status")}
            </th><th>{t("Actions")}</th>
          </tr>
        </thead>
        <tbody>
          {#each info.offers.providers as p (p.id)}
            <tr>
              <td>{p.name}</td>
              <td>
                {p.protocol} · <code>{p.base}</code><br /><small class="detail">
                  {p.models.join(", ")}
                </small>
                {#if replacing === p.id}
                  <ReplaceKey
                    name={p.name}
                    path={"/me/providers/" + p.id}
                    {save}
                    close={() => (replacing = undefined)}
                  />
                {/if}
              </td>
              <td>{label(p.status, p.moved)}</td>
              <td>
                <button
                  onclick={() =>
                    (replacing = replacing === p.id ? undefined : p.id)}
                >
                  {t("Replace key")}
                </button>
                <button onclick={() => withdraw("providers", p.id, p.name)}>
                  {t("Withdraw")}
                </button>
              </td>
            </tr>
          {/each}
          {#each info.offers.gemini as g (g.id)}
            <tr>
              <td>{g.name}</td>
              <td>Gemini · {g.project}</td>
              <td>{label(g.status, g.moved)}</td>
              <td>
                <button onclick={() => withdraw("gemini", g.id, g.name)}>
                  {t("Withdraw")}
                </button>
              </td>
            </tr>
          {/each}
          {#each info.offers.chatgpt as c (c.id)}
            <tr>
              <td>{c.name}</td>
              <td>ChatGPT</td>
              <td>{label(c.status, c.moved)}</td>
              <td>
                <button onclick={() => withdraw("chatgpt", c.id, c.name)}>
                  {t("Withdraw")}
                </button>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</section>

<style>
  h3 {
    margin-top: 24px;
  }
  .notice {
    color: var(--muted);
  }
  .warning {
    border-left: 3px solid #d29922;
    padding-left: 12px;
    color: inherit;
  }
</style>
