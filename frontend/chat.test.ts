import assert from "node:assert/strict";
import test from "node:test";
import { ask } from "./src/lib/chat.ts";

test("DeepSeek reasoning stays out of the visible reply and the next turn", async (t) => {
  const history: string[] = [];
  t.mock.method(
    globalThis,
    "fetch",
    async (_url: string, init: RequestInit) => {
      history.push(String(init.body));
      return new Response(
        'data: {"choices":[{"delta":{"reasoning_content":"private"}}]}\n\n' +
          'data: {"choices":[{"delta":{"content":"answer"}}]}\n\n' +
          "data: [DONE]\n\n",
      );
    },
  );
  const model = { id: "deepseek-reasoner", endpoint: "chat/completions" };
  let answer = "";
  await ask("", model, [], t.signal, (part) => (answer += part));
  assert.equal(answer, "answer");
  await ask(
    "",
    model,
    [{ role: "assistant", text: answer }],
    t.signal,
    () => {},
  );
  assert.deepEqual(JSON.parse(history[1]!).messages, [
    { role: "assistant", content: "answer" },
  ]);
});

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
