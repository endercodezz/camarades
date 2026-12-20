<script lang="ts">
  import type { Member, OfferStatus } from "./api";
  import { t } from "./i18n.svelte";
  import { confirmAction } from "./Confirmation.svelte";
  import ChatGPT from "./ChatGPT.svelte";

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
    accountConsent = $state(false);

  async function offer(event: SubmitEvent & { currentTarget: HTMLFormElement }) {
    event.preventDefault();
    const form = event.currentTarget;
    const data = new FormData(form);
    const models = String(data.get("models"))
      .split(/[\s,]+/)
      .filter(Boolean);
    if (
      await save("/me/providers", "POST", {
        name: data.get("name"),
        base: data.get("base"),
        protocol: data.get("protocol"),
        secret: data.get("secret"),
        models,
        consent: keyConsent,
      })
    ) {
      form.reset();
      keyConsent = false;
    }
  }
  const label = (status: OfferStatus) =>
    status === "pending"
      ? t("Awaiting approval")
      : status === "rejected"
        ? t("Rejected")
        : t("Approved");
  async function withdraw(kind: "providers" | "chatgpt", id: number, name: string) {
    if (await confirmAction(t("Withdraw") + " " + name + "?"))
      await save("/me/" + kind + "/" + id, "DELETE");
  }
</script>

<section id="share">
  <h2>{t("Share access")}</h2>
  <p>
    {t(
      "Offer your own provider key or ChatGPT account to your team. An administrator approves each offer before teammates can use it. You can withdraw it at any time.",
    )}
  </p>

  <h3>{t("Provider API key")}</h3>
  <p class="notice">
    {t(
      "After approval, requests from your team to these models use your key and are billed to your provider account. Nobody, including administrators, can see the key. Make sure the provider’s terms allow team use.",
    )}
  </p>
  <form class="inline offer" onsubmit={offer}>
    <label>{t("Name")}<input name="name" required maxlength="160" /></label>
    <label>
      {t("HTTPS base URL")}<input
        name="base"
        type="url"
        required
        placeholder="https://api.example.com/v1"
      />
    </label>
    <label>
      {t("Protocol")}<select name="protocol">
        <option value="openai">OpenAI</option>
        <option value="anthropic">Anthropic</option>
      </select>
    </label>
    <label>
      {t("Provider key")}<input
        name="secret"
        type="password"
        autocomplete="off"
        required
      />
    </label>
    <label>
      {t("Model IDs, comma-separated")}<input
        name="models"
        required
        placeholder="gpt-5, gpt-5-mini"
      />
    </label>
    <label class="consent">
      <input type="checkbox" bind:checked={keyConsent} required />
      {t("I agree that my team will use this key at my expense.")}
    </label>
    <button class="primary" disabled={!keyConsent}>{t("Offer key")}</button>
  </form>

  <h3>{t("ChatGPT account")}</h3>
  <p class="notice warning" role="note">
    {t(
      "Sharing a ChatGPT account with other people may violate OpenAI’s terms of use. OpenAI can limit or permanently ban the account. Your teammates’ requests will spend your subscription limits. You share the account at your own risk.",
    )}
  </p>
  <label class="consent">
    <input type="checkbox" bind:checked={accountConsent} />
    {t(
      "I understand the account may be banned and agree to share it with my team.",
    )}
  </label>
  <ChatGPT
    {token}
    active
    accounts={[]}
    {save}
    endpoint="/me/chatgpt/"
    consent={accountConsent}
  />

  {#if info.offers.providers.length || info.offers.chatgpt.length}
    <h3>{t("My offers")}</h3>
    <div class="scroll">
      <table>
        <thead>
          <tr>
            <th>{t("Name")}</th><th>{t("Details")}</th><th>{t("Status")}</th
            ><th>{t("Actions")}</th>
          </tr>
        </thead>
        <tbody>
          {#each info.offers.providers as p (p.id)}
            <tr>
              <td>{p.name}</td>
              <td>
                {p.protocol} · <code>{p.base}</code><br /><small class="detail"
                  >{p.models.join(", ")}</small
                >
              </td>
              <td>{label(p.status)}</td>
              <td>
                <button onclick={() => withdraw("providers", p.id, p.name)}>
                  {t("Withdraw")}
                </button>
              </td>
            </tr>
          {/each}
          {#each info.offers.chatgpt as c (c.id)}
            <tr>
              <td>{c.name}</td>
              <td>ChatGPT</td>
              <td>{label(c.status)}</td>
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
  .consent {
    display: flex;
    gap: 8px;
    align-items: flex-start;
    flex-direction: row;
  }
  .consent input {
    width: auto;
    margin-top: 3px;
  }
</style>
