<script lang="ts">
  import { onDestroy, tick } from "svelte";
  import { t, message } from "./i18n.svelte";
  import { ask, loadModels, type ChatModel, type Message } from "./chat";

  let { key = $bindable("") }: { key: string } = $props();
  let models = $state<ChatModel[]>(),
    selected = $state(""),
    draft = $state(""),
    error = $state(""),
    messages = $state<Message[]>([]),
    pending = $state<AbortController>();
  let log = $state<HTMLElement>();
  const model = $derived(models?.find((m) => m.id === selected));
  onDestroy(() => pending?.abort());

  async function run(work: (signal: AbortSignal) => Promise<void>) {
    if (pending) return;
    const control = new AbortController();
    pending = control;
    error = "";
    try {
      await work(control.signal);
    } catch (e) {
      if (!control.signal.aborted)
        error = e instanceof Error ? e.message : "Connection failed";
    } finally {
      pending = undefined;
    }
  }

  function connect() {
    return run(async (signal) => {
      models = undefined;
      models = (await loadModels(key.trim(), signal)).filter((m) => m.endpoint);
      if (!models.some((m) => m.id === selected))
        selected = models[0]?.id ?? "";
    });
  }

  async function scroll() {
    await tick();
    log?.scrollTo({ top: log.scrollHeight });
  }

  async function submit() {
    const text = draft.trim(),
      target = model;
    if (!text || !target || pending) return;
    const history: Message[] = [...messages, { role: "user", text }];
    messages = [...history, { role: "assistant", text: "" }];
    draft = "";
    const reply = messages[messages.length - 1];
    void scroll();
    await run((signal) =>
      ask(key.trim(), target, history, signal, (part) => {
        reply.text += part;
        void scroll();
      }),
    );
    // Without an answer, return the question to the form for another try.
    if (!reply.text) {
      messages = messages.slice(0, -2);
      draft ||= text;
    }
  }
</script>

<p>
  {t(
    "Requests use your Camarades key and count toward its limits. The key and messages stay on this page only.",
  )}
</p>
<form
  class="inline"
  onsubmit={(e) => {
    e.preventDefault();
    connect();
  }}
>
  <label class="wide">
    {t("Camarades API key")}<input
      required
      type="password"
      autocomplete="off"
      placeholder="sk-cm-…"
      bind:value={key}
      oninput={() => (models = undefined)}
      disabled={!!pending}
    />
  </label>
  {#if models?.length}
    <label>
      {t("Model")}<select bind:value={selected} disabled={!!pending}>
        {#each models as m (m.id)}<option value={m.id}>{m.id}</option>{/each}
      </select>
    </label>
  {/if}
  <button class={{ primary: !models }} disabled={!!pending}>
    {t("Load models")}
  </button>
</form>
{#if models && !models.length}<p>{t("No models configured.")}</p>{/if}
{#if messages.length}
  <div class="log" bind:this={log} role="log">
    {#each messages as item}
      <article class={item.role}>
        <b>{item.role === "user" ? t("You") : t("Model")}</b>
        <div class="text">
          {item.text || (pending ? t("Waiting for a reply…") : "")}
        </div>
      </article>
    {/each}
  </div>
{/if}
{#if error}<p role="alert">{message(error)}</p>{/if}
{#if model}
  <form
    onsubmit={(e) => {
      e.preventDefault();
      submit();
    }}
  >
    <label class="draft">
      {t("Message")}<textarea
        rows="3"
        bind:value={draft}
        onkeydown={(e) => {
          if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
            e.preventDefault();
            submit();
          }
        }}></textarea>
    </label>
    <div class="actions">
      {#if pending}
        <button type="button" onclick={() => pending?.abort()}>
          {t("Stop")}
        </button>
      {:else}
        <button class="primary" disabled={!draft.trim()}>{t("Send")}</button>
        {#if messages.length}<button
            type="button"
            onclick={() => {
              messages = [];
              error = "";
            }}
          >
            {t("Clear chat")}
          </button>{/if}
      {/if}
    </div>
  </form>
{/if}

<style>
  .log {
    display: grid;
    gap: 12px;
    max-height: 55vh;
    overflow: auto;
    margin-bottom: 18px;
  }
  article {
    padding: 14px 16px;
    border: 1px solid var(--line);
    border-radius: 9px;
    min-width: 0;
  }
  article.user {
    background: var(--selected);
    border-color: transparent;
  }
  .text {
    margin-top: 4px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .draft {
    max-width: none;
    margin-bottom: 12px;
  }
  textarea {
    font: inherit;
    font-weight: 400;
    width: 100%;
    padding: 10px 12px;
    resize: vertical;
    color: var(--ink);
    background: var(--bg);
    border: 1px solid var(--line);
    border-radius: 7px;
  }
</style>
