export type Item = { id: number; name: string; enabled: boolean };
export type OfferStatus = "pending" | "approved" | "rejected";
export type Connection = {
  live: boolean;
  diagnostic: {
    kind:
      "ok" | "auth" | "billing" | "limit" | "network" | "timeout" | "service";
    at: string;
    http?: number;
    retryAt?: string;
  } | null;
};
export type Provider = Item &
  Connection & {
    ownerTeam: number | null;
    protocol: string;
    base: string;
    status: OfferStatus;
    owner: string | null;
    consented: string | null;
    // A key waits until then after reaching a limit or an error.
    paused: string | null;
    // HTTP status of the last refusal of the key itself (401, 402 or 403).
    fault: number | null;
    faulted: string | null;
    // The owner left the team this resource was offered to.
    moved: boolean;
  };
// A model a provider offers. chat is false for embeddings, images and speech.
export type Listed = { id: string; chat: boolean };
export type Model = Item &
  Quota & {
    team: number;
    upstream: string;
    provider: string;
    providerId: number;
    available: boolean;
    // Personal keys are spread over the main and backup provider keys.
    balance: boolean;
    // Backup provider keys, tried in this order after the main one.
    fallbacks: { provider: number; name: string; upstream: string | null }[];
  };
// A null limit means unlimited. Requests and tokens are limited separately.
export type Quota = {
  used: number;
  daily: number | null;
  tokens: number;
  tokenDaily: number | null;
};
// limitFrom turns a form with LimitField into the request body.
export function limitFrom(form: HTMLFormElement) {
  const data = new FormData(form);
  return data.get("unlimited")
    ? { unlimited: true }
    : { daily: Number(data.get("daily")) };
}
export type Entry = {
  id: string;
  name: string;
  member: number;
  model: string;
  started: string;
  endpoint: string;
  status: number | null;
  ms: number | null;
  detail: string | null;
  charged: boolean;
  // null when the provider did not report usage.
  tokens: number | null;
};
type Group = Quota & { name: string };
export type Member = {
  name: string;
  team: Group;
  // models is null when the key opens every model of the team.
  keys: (Group & { id: number; models: string[] | null })[];
  models: Group[];
  offers: {
    gemini: (Item & {
      kind: "gemini" | "antigravity";
      project: string;
      status: OfferStatus;
      moved: boolean;
    })[];
    providers: {
      id: number;
      name: string;
      base: string;
      protocol: string;
      status: OfferStatus;
      enabled: boolean;
      moved: boolean;
      models: string[];
    }[];
    chatgpt: {
      id: number;
      name: string;
      status: OfferStatus;
      enabled: boolean;
      moved: boolean;
    }[];
  };
};
type LimitWindow = {
  usedPercent: number;
  windowDurationMins: number | null;
  resetsAt: number | null;
};
export type Release = {
  current: string;
  repository?: string;
  latest?: string;
  url?: string;
  published?: string;
  checked?: string;
  update: boolean;
};
export type Snapshot = {
  release: Release;
  gemini: (Item &
    Connection & {
      kind: "gemini" | "antigravity";
      project: string;
      paused: string | null;
      moved: boolean;
      status: OfferStatus;
      owner: string | null;
      team: number | null;
      consented: string;
    })[];
  chatgpt: (Connection & {
    id: number;
    name: string;
    checked: string;
    enabled: boolean;
    paused: string | null;
    moved: boolean;
    status: OfferStatus;
    owner: string | null;
    team: number | null;
    consented: string | null;
    limits: {
      primary: LimitWindow | null;
      secondary: LimitWindow | null;
    } | null;
  })[];
  teams: (Group & { id: number; defaultKeyDaily: number | null })[];
  accounts: (Item & {
    team: number;
    role: string;
    twoFactor: boolean;
    blockedUntil: string | null;
    sessions: number;
  })[];
  team: Group;
  providers: Provider[];
  models: Model[];
  keys: (Item &
    Quota & { team: number; account: number; models: number[] | null })[];
  usage: { date: string; count: number; errors: number }[];
  logs: Entry[];
};

export class RequestError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export async function request<T>(
  token: string,
  path = "state",
  method = "GET",
  body?: object,
  signal?: AbortSignal,
  wait = 15000,
): Promise<T> {
  const timeout = AbortSignal.timeout(wait);
  const response = await fetch(path.startsWith("/") ? path : "/admin/" + path, {
    method,
    headers: {
      Authorization: "Bearer " + token,
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
    redirect: "error",
    signal: signal ? AbortSignal.any([signal, timeout]) : timeout,
  });
  const data = response.status === 204 ? undefined : await response.json();
  if (!response.ok)
    throw new RequestError(
      response.status,
      data?.error?.message ?? "Request failed",
    );
  return data;
}
