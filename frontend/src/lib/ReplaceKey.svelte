<script lang="ts">
  import { t } from "./i18n.svelte";
  // Puts a new secret into an existing provider. Models and limits stay.
  let {
    name,
    path,
    save,
    close,
  }: {
    name: string;
    path: string;
    save: (path: string, method: string, body?: object) => Promise<boolean>;
    close: () => void;
  } = $props();
  let secret = $state(""),
    consent = $state(false);
  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (await save(path, "PATCH", { secret, consent })) close();
  }
</script>

<form class="replace-key" onsubmit={submit}>
  <label>
    {t("New provider key")} · {name}<input
      type="password"
      autocomplete="off"
      required
      bind:value={secret}
    />
  </label>
  <label class="consent">
    <input type="checkbox" required bind:checked={consent} />
    <span>
      {t(
        "I accept the risk of a provider ban and agree to pay for team requests using this key.",
      )}
    </span>
  </label>
  <div class="actions">
    <button class="primary" disabled={!consent}>{t("Replace key")}</button>
    <button type="button" onclick={close}>{t("Cancel")}</button>
  </div>
</form>

<style>
  form {
    display: grid;
    gap: 8px;
    margin-top: 8px;
    max-width: 30rem;
    white-space: normal;
  }
  label {
    display: grid;
    gap: 4px;
  }
  .consent {
    display: flex;
    align-items: start;
    gap: 8px;
  }
  .consent input {
    flex: none;
    width: auto;
    min-height: 0;
    margin-top: 3px;
  }
</style>
