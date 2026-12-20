import assert from "node:assert/strict";
import test from "node:test";
import { ask } from "./src/lib/chat.ts";

for (const [label, chunks, error] of [
  [
    "terminal event",
    ['data: {"choices":[{"delta":{"content":"ok"}}]}\n', "data: [DO", "NE]\n"],
    null,
  ],
  ["malformed JSON", ["data: broken\n"], SyntaxError],
  ["oversized partial line", ["x".repeat(1024 * 1024), "y"], /line too long/],
] as const) {
  test(label, { timeout: 3000 }, async (t) => {
    let canceled = false;
    const stream = new ReadableStream({
      start(controller) {
        for (const chunk of chunks)
          controller.enqueue(new TextEncoder().encode(chunk));
      },
      cancel() {
        canceled = true;
      },
    });
    t.mock.method(globalThis, "fetch", async () => new Response(stream));
    let text = "";
    const result = ask(
      "",
      { id: "local", endpoint: "responses" },
      [],
      t.signal,
      (part) => {
        text += part;
      },
    );
    if (error) await assert.rejects(result, error);
    else {
      await result;
      assert.equal(text, "ok");
    }
    await new Promise((resolve) => setImmediate(resolve));
    assert.equal(canceled, true);
  });
}
