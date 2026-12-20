<script module lang="ts">
  let prompt = $state<{ text: string; finish: (ok: boolean) => void }>();
  export function confirmAction(text: string) {
    return new Promise<boolean>((finish) => {
      prompt = { text, finish };
    });
  }
</script>

<script lang="ts">
  import { t } from "./i18n.svelte";
  import { onDestroy } from "svelte";
  function finish(ok: boolean) {
    prompt?.finish(ok);
    prompt = undefined;
  }
  onDestroy(() => finish(false));
</script>

{#if prompt}
  <dialog
    aria-labelledby="confirm-title"
    {@attach (node) => node.showModal()}
    onclose={(e) => finish(e.currentTarget.returnValue === "confirm")}
  >
    <div class="box-title" id="confirm-title"><b>{t("Confirm action")}</b></div>
    <p>{prompt.text}</p>
    <form method="dialog" class="actions">
      <button value="cancel">{t("Cancel")}</button>
      <button class="primary" value="confirm">{t("Confirm")}</button>
    </form>
  </dialog>
{/if}
