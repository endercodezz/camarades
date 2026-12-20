export type ChatModel = { id: string; endpoint: string };
export type Message = { role: "user" | "assistant"; text: string };

async function fail(response: Response): Promise<never> {
  const data = await response.json().catch(() => undefined);
  throw new Error(data?.error?.message ?? "Connection failed");
}

const headers = (key: string) => ({
  Authorization: "Bearer " + key,
  "Content-Type": "application/json",
});

export async function loadModels(
  key: string,
  signal: AbortSignal,
): Promise<ChatModel[]> {
  const response = await fetch("/v1/models", {
    headers: headers(key),
    redirect: "error",
    signal,
  });
  if (!response.ok) return fail(response);
  return (await response.json()).data;
}

function payload(model: ChatModel, messages: Message[]) {
  if (model.endpoint === "responses")
    return {
      model: model.id,
      stream: true,
      store: false,
      input: messages.map(({ role, text }) => ({
        type: "message",
        role,
        content: [
          { type: role === "user" ? "input_text" : "output_text", text },
        ],
      })),
    };
  const history = messages.map(({ role, text }) => ({ role, content: text }));
  return {
    model: model.id,
    stream: true,
    messages: history,
    ...(model.endpoint === "messages" ? { max_tokens: 4096 } : {}),
  };
}

// Reads one event of any supported protocol.
export function readEvent(data: string): { text?: string; done?: boolean } {
  if (data === "[DONE]") return { done: true };
  const event = JSON.parse(data);
  if (event.error || event.type === "error" || event.type === "response.failed")
    throw new Error("Provider rejected request");
  switch (event.type) {
    case "response.output_text.delta":
    case "response.refusal.delta":
      return { text: event.delta };
    case "response.completed":
    case "response.incomplete":
    case "message_stop":
      return { done: true };
    case "content_block_delta":
      return { text: event.delta?.text };
  }
  const choice = event.choices?.[0];
  return {
    text: choice?.delta?.content ?? undefined,
    done: !!choice?.finish_reason,
  };
}

export async function ask(
  key: string,
  model: ChatModel,
  messages: Message[],
  signal: AbortSignal,
  onText: (text: string) => void,
) {
  const response = await fetch("/v1/" + model.endpoint, {
    method: "POST",
    headers: headers(key),
    redirect: "error",
    body: JSON.stringify(payload(model, messages)),
    signal,
  });
  if (!response.ok) return fail(response);
  if (!response.body) throw new Error("Connection failed");
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  const maxLine = 1024 * 1024;
  let buffer = "",
    empty = true;
  try {
    for (;;) {
      const chunk = await reader.read();
      const lines = (buffer + (chunk.value ?? "")).split("\n");
      if (lines.some((line) => line.length > maxLine))
        throw new Error("Response line too long");
      buffer = chunk.done ? "" : (lines.pop() ?? "");
      for (const line of lines) {
        if (!line.startsWith("data:")) continue;
        const event = readEvent(line.slice(5).trim());
        if (event.text) {
          empty = false;
          onText(event.text);
        }
        if (event.done) {
          if (empty) throw new Error("The model returned no text");
          return;
        }
      }
      if (chunk.done) throw new Error("The response was interrupted");
    }
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}
