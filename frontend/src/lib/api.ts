export type Item = { id: number; name: string; enabled: boolean };
export type Provider = Item & { protocol: string; base: string };
export type Model = Item & { provider: string; available: boolean };
export type Quota = { used: number; daily: number };
export type Entry = {
  name: string;
  member: number;
  model: string;
  started: string;
  endpoint: string;
  status: number | null;
  ms: number | null;
};
export type Snapshot = {
  team: Quota;
  providers: Provider[];
  models: Model[];
  keys: (Item & Quota)[];
  usage: { date: string; count: number; errors: number }[];
  logs: Entry[];
};

export async function request<T>(
  token: string,
  path = "state",
  method = "GET",
  body?: object,
): Promise<T> {
  const response = await fetch("/admin/" + path, {
    method,
    headers: {
      Authorization: "Bearer " + token,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
    redirect: "error",
    signal: AbortSignal.timeout(15000),
  });
  const data = response.status === 204 ? undefined : await response.json();
  if (!response.ok) throw new Error(data?.error?.message ?? "Request failed");
  return data;
}
