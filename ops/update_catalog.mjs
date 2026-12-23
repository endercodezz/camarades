// Refreshes internal/app/catalog.json, the model facts the gateway passes to
// clients: node ops/update_catalog.mjs [downloaded api.json]
// Source: https://models.dev (MIT). An entry is [context, input, output, flags, efforts]:
// i images, r reasoning, t tools, c reasoning_content must be replayed,
// n not a chat model. Efforts are the reasoning_effort values it accepts.
import { readFile, writeFile } from "node:fs/promises";

const providers = ["anthropic", "openai", "google", "deepseek", "mistral", "meta", "opencode", "opencode-go", "openrouter"];
const file = process.argv[2];
const source = file
  ? JSON.parse(await readFile(file, "utf8"))
  : await (await fetch("https://models.dev/api.json")).json();
const lines = providers.map((provider) => {
  const models = Object.entries(source[provider].models).sort(([a], [b]) => (a < b ? -1 : 1));
  const rows = models.map(([id, m]) => {
    const chat = (!m.type || m.type === "chat") && m.modalities.output.join() === "text";
    const efforts = (m.reasoning_options?.find((o) => o.type === "effort")?.values ?? []).join(" ");
    const flags =
      (m.modalities.input.includes("image") ? "i" : "") +
      (m.reasoning ? "r" : "") +
      (m.tool_call ? "t" : "") +
      (m.interleaved?.field === "reasoning_content" ? "c" : "") +
      (chat ? "" : "n");
    return `  ${JSON.stringify(id)}: ${JSON.stringify([m.limit.context, m.limit.input ?? 0, m.limit.output, flags, efforts])}`;
  });
  return ` ${JSON.stringify(provider)}: {\n${rows.join(",\n")}\n }`;
});
await writeFile(new URL("../internal/app/catalog.json", import.meta.url), `{\n${lines.join(",\n")}\n}\n`);
