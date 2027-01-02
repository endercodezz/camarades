import type {
  Connection,
  Model,
  OfferStatus,
  Provider,
  Quota,
  Snapshot,
} from "./api";

type Source = Connection & {
  status: OfferStatus;
  enabled: boolean;
  paused: string | null;
};
type Reason =
  | NonNullable<Connection["diagnostic"]>["kind"]
  | "unknown"
  | "disabled"
  | "providerDisabled"
  | "pending"
  | "rejected"
  | "inactive"
  | "paused"
  | "teamQuota"
  | "modelQuota"
  | "keyQuota"
  | "noKey"
  | "noRoute"
  | "noAccount";

export type Diagnosis = {
  reason: Reason;
  event?: Connection["diagnostic"];
  until?: string | null;
  backup?: "ok" | "unknown";
};

export function connectionStatus(source: Source, now = Date.now()): Diagnosis {
  if (source.status !== "approved") return { reason: source.status };
  if (!source.enabled) return { reason: "disabled" };
  if (!source.live) return { reason: "inactive" };
  const event = source.diagnostic;
  const until = source.paused ?? event?.retryAt;
  const waiting = until && Date.parse(until) > now;
  if (waiting && (!event || event.kind === "ok"))
    return { reason: "paused", until };
  // Once a reported retry interval expires, only a new call confirms recovery.
  if (event?.kind === "limit" && until && !waiting)
    return { reason: "unknown", event };
  return {
    reason: event?.kind ?? "unknown",
    event,
    until: waiting ? until : null,
  };
}

// Subscription adapters register a pool here. Key-based providers use the
// same path regardless of brand. Only live accounts in scope may serve a team.
function pool(data: Snapshot, provider: Provider) {
  switch (provider.protocol) {
    case "codex":
      return data.chatgpt;
    case "gemini":
    case "antigravity":
      return data.gemini.filter((a) => a.kind === provider.protocol);
  }
}

function best(list: Diagnosis[]): Diagnosis {
  const ok = list.find((x) => x.reason === "ok");
  if (ok) return ok;
  const unknown = list.find((x) => x.reason === "unknown");
  if (unknown) return unknown;
  return list.reduce((a, b) =>
    b.until && (!a.until || Date.parse(b.until) < Date.parse(a.until)) ? b : a,
  );
}

export function providerStatus(
  data: Snapshot,
  p: Provider,
  team?: number,
): Diagnosis {
  if (!p.live) return connectionStatus(p);
  if (team !== undefined && p.ownerTeam !== null && p.ownerTeam !== team)
    return { reason: "inactive" };
  const accounts = pool(data, p);
  if (!accounts) return connectionStatus(p);
  const eligible = accounts.filter(
    (a) => team === undefined || a.team === null || a.team === team,
  );
  const active = eligible.filter((a) => a.live);
  if (!active.length)
    return eligible.length
      ? connectionStatus(eligible[0])
      : { reason: "noAccount" };
  return best(active.map((a) => connectionStatus(a)));
}

const exhausted = (q: Quota) =>
  (q.daily !== null && q.used >= q.daily) ||
  (q.tokenDaily !== null && q.tokens >= q.tokenDaily);

export function modelStatus(data: Snapshot, m: Model): Diagnosis {
  if (!m.enabled) return { reason: "disabled" };
  const team = data.teams.find((t) => t.id === m.team);
  if (team && exhausted(team)) return { reason: "teamQuota" };
  if (exhausted(m)) return { reason: "modelQuota" };
  const p = data.providers.find((p) => p.id === m.providerId);
  if (!p) return { reason: "noRoute" };
  const main = providerStatus(data, p, m.team);
  if (main.reason === "disabled") main.reason = "providerDisabled";
  if (main.reason !== "ok") {
    const ids = new Set(m.fallbacks.map((b) => b.provider));
    const backups = data.providers.filter(
      (b) =>
        b.id !== p.id &&
        b.live &&
        (b.ownerTeam === null || b.ownerTeam === m.team) &&
        (ids.has(b.id) ||
          (p.live &&
            (p.ownerTeam === null || p.ownerTeam === m.team) &&
            p.protocol === "opencode" &&
            b.protocol === p.protocol &&
            b.base === p.base)),
    );
    if (backups.length) {
      const alt = best(backups.map((b) => connectionStatus(b)));
      if (
        alt.reason === "ok" ||
        (alt.reason === "unknown" && main.reason !== "unknown")
      )
        main.backup = alt.reason;
    }
  }
  if (main.reason !== "ok" && main.reason !== "unknown" && !main.backup)
    return main;
  const keys = data.keys.filter(
    (k) =>
      k.team === m.team &&
      k.enabled &&
      (k.models === null || k.models.includes(m.id)) &&
      data.accounts.some(
        (a) => a.id === k.account && a.enabled && a.team === m.team,
      ),
  );
  if (!keys.length) return { reason: "noKey" };
  if (keys.every(exhausted)) return { reason: "keyQuota" };
  return main;
}

export function usable(d: Diagnosis) {
  return d.reason === "ok" || d.reason === "unknown" || !!d.backup;
}

export const messages = {
  ok: ["Last request succeeded", ""],
  unknown: ["No current data", "Try the test chat."],
  pending: ["Awaiting approval", "Review the offer."],
  rejected: ["Rejected", "Choose an approved connection."],
  disabled: ["Disabled", "Enable the resource."],
  providerDisabled: [
    "Connection disabled",
    "Enable the provider or its account.",
  ],
  inactive: ["No team access", "Check the owner and team."],
  paused: ["On hold", "Wait for the pause to end."],
  auth: ["Access denied", "Check credentials and permissions."],
  billing: ["Payment required", "Check the provider balance."],
  limit: ["Provider rate limit", "Wait or use another connection."],
  network: ["Network error", "Check the endpoint and network."],
  timeout: ["Provider timeout", "Check provider latency."],
  service: ["Provider error", "Check provider availability."],
  teamQuota: [
    "Team quota used",
    "Review local limits or wait until 00:00 UTC.",
  ],
  modelQuota: [
    "Model quota used",
    "Review local limits or wait until 00:00 UTC.",
  ],
  keyQuota: ["Key quotas used", "Review local limits or wait until 00:00 UTC."],
  noKey: ["No eligible key", "Grant a team key access to this model."],
  noRoute: ["No working provider", "Check the provider and backup keys."],
  noAccount: ["No eligible account", "Connect an account for this team."],
} as const satisfies Record<Reason, readonly [string, string]>;
