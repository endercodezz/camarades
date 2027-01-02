import assert from "node:assert/strict";
import test from "node:test";
import {
  connectionStatus,
  modelStatus,
  usable,
} from "./src/lib/diagnostics.ts";
import type { Model, Provider, Snapshot } from "./src/lib/api.ts";

const at = "2027-01-01T00:00:00Z";
const ok = { kind: "ok" as const, at };
const auth = { kind: "auth" as const, http: 403, at };
const base = {
  enabled: true,
  live: true,
  status: "approved" as const,
  paused: null,
  diagnostic: null,
};

function setup(protocol = "openai") {
  const primary = {
    ...base,
    id: 1,
    ownerTeam: null,
    protocol,
    base: "https://example.test",
    diagnostic: auth,
  } as Provider;
  const backup = { ...primary, id: 2, diagnostic: ok };
  const model = {
    enabled: true,
    id: 10,
    team: 1,
    providerId: 1,
    daily: null,
    used: 2,
    fallbacks: [{ provider: 2 }],
  } as Model;
  const data = {
    providers: [primary, backup],
    teams: [{ id: 1, daily: 5, used: 0 }],
    accounts: [{ id: 3, enabled: true, team: 1 }],
    keys: [
      {
        team: 1,
        enabled: true,
        account: 3,
        models: null,
        daily: null,
        used: 100,
      },
    ],
    gemini: [],
    chatgpt: [],
  } as Snapshot;
  return { data, model, primary, backup };
}

test("connection lifecycle and an expired retry window", () => {
  const retryAt = "2027-01-01T00:01:00Z";
  const source = {
    ...base,
    diagnostic: { kind: "limit" as const, http: 429, at, retryAt },
  };
  assert.equal(connectionStatus(base).reason, "unknown");
  assert.equal(
    connectionStatus({ ...source, status: "pending" }).reason,
    "pending",
  );
  assert.equal(
    connectionStatus({ ...source, enabled: false }).reason,
    "disabled",
  );
  assert.equal(connectionStatus(source, Date.parse(at)).until, retryAt);
  assert.equal(connectionStatus(source, Date.parse(retryAt)).reason, "unknown");
  assert.equal(connectionStatus({ ...source, diagnostic: ok }).reason, "ok");
});

test("a usable backup must be approved and in scope", () => {
  const { data, model, backup } = setup();
  const result = modelStatus(data, model);
  assert.equal(result.reason, "auth");
  assert.equal(result.backup, "ok");
  assert.ok(usable(result));
  backup.ownerTeam = 2;
  assert.equal(usable(modelStatus(data, model)), false);
  backup.ownerTeam = null;
  backup.live = false;
  assert.equal(usable(modelStatus(data, model)), false);
});

test("local team, model and scoped key quotas are distinct", () => {
  const { data, model } = setup();
  data.teams[0].used = 5;
  assert.equal(modelStatus(data, model).reason, "teamQuota");
  data.teams[0].daily = null;
  model.daily = 2;
  assert.equal(modelStatus(data, model).reason, "modelQuota");
  model.daily = null;
  data.keys[0].daily = 50;
  assert.equal(modelStatus(data, model).reason, "keyQuota");
  data.keys[0].models = [11];
  assert.equal(modelStatus(data, model).reason, "noKey");
});

test("a used up token quota blocks like a request quota", () => {
  const { data, model } = setup();
  const spent = { tokenDaily: 10, tokens: 10 };
  Object.assign(data.keys[0], spent);
  assert.equal(modelStatus(data, model).reason, "keyQuota");
  Object.assign(model, spent);
  assert.equal(modelStatus(data, model).reason, "modelQuota");
  Object.assign(data.teams[0], spent);
  assert.equal(modelStatus(data, model).reason, "teamQuota");
  for (const q of [data.teams[0], model, data.keys[0]]) q.tokens = 9;
  assert.equal(modelStatus(data, model).reason, "auth");
});

test("subscription pools exclude moved and other-team accounts", () => {
  const { data, model } = setup("gemini");
  model.fallbacks = [];
  data.gemini = [
    { ...base, kind: "gemini", team: 2, diagnostic: ok },
    { ...base, kind: "gemini", team: 1, diagnostic: auth },
    { ...base, kind: "antigravity", team: 1, diagnostic: ok },
  ] as Snapshot["gemini"];
  assert.equal(modelStatus(data, model).reason, "auth");
  data.gemini[0].team = null;
  assert.equal(modelStatus(data, model).reason, "ok");
  data.gemini[0].live = false;
  assert.equal(modelStatus(data, model).reason, "auth");
});

test("OpenCode rotates within a plan, not across plans", () => {
  const { data, model, backup } = setup("opencode");
  model.fallbacks = [];
  assert.equal(modelStatus(data, model).backup, "ok");
  backup.base += "/go";
  assert.equal(modelStatus(data, model).backup, undefined);
});
