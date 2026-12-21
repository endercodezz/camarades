<script lang="ts">
  import { encode } from "uqr";
  import { t } from "./i18n.svelte";
  import Icon from "./Icon.svelte";

  let {
    uri,
    secret,
    busy,
    cancel,
  }: {
    uri: string;
    secret: string;
    busy: boolean;
    cancel: () => void;
  } = $props();

  let copying = $state<"Copying…" | "Copied" | "Copy failed">();

  async function copy() {
    copying = "Copying…";
    try {
      await navigator.clipboard.writeText(secret);
      copying = "Copied";
    } catch {
      copying = "Copy failed";
    }
  }

  function draw(canvas: HTMLCanvasElement) {
    const ctx = canvas.getContext("2d");
    if (!ctx) return;
    const { data, size } = encode(uri, { border: 4, ecc: "M" });
    canvas.width = canvas.height = size * 5;
    ctx.scale(5, 5);
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, size, size);
    ctx.fillStyle = "#000";
    data.forEach((row, y) =>
      row.forEach((dark, x) => {
        if (dark) ctx.fillRect(x, y, 1, 1);
      }),
    );
  }
</script>

<p>
  {t("Scan the QR code in your authenticator and confirm within 10 minutes.")}
</p>
<canvas {@attach draw} aria-label={t("Authenticator QR code")}></canvas>
<p>{t("Or enter this key manually (TOTP, SHA-1, 6 digits, 30 seconds).")}</p>
<code>{secret}</code>
<div class="actions">
  <button onclick={copy} disabled={copying === "Copying…"}>
    <Icon name={copying === "Copied" ? "check" : "copy"} size={16} />
    {t("Copy key")}
  </button>
  <button disabled={busy} onclick={cancel}>{t("Cancel")}</button>
  <span role="status" class={{ bad: copying === "Copy failed" }}>
    {copying ? t(copying) : ""}
  </span>
</div>

<style>
  canvas {
    display: block;
    margin-top: 12px;
    max-width: 100%;
    image-rendering: pixelated;
  }
  code {
    display: block;
    user-select: all;
    overflow-wrap: anywhere;
    margin-top: 8px;
  }
</style>
