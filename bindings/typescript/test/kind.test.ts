import { beforeAll, describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { pathToFileURL } from "node:url";

import { anyReason, decision, defineKind, type InputOf, Sigil, t } from "../src/index.js";
import { SigilWorker } from "../src/worker.js";
import { DEPLOY_GATES, HAVE_WASM, json, ROOT, sigilFiles, WASM } from "./fixtures.js";
import { Block, Collecting, Everything, Minimal, Route, Routing } from "./kinds/coverage.js";
import { AccessGrant, AlertRouting, Approve, DeployApproval, Deny, Deployer, Reader } from "./kinds/examples.js";

describe("schema() equals the kind files the Go hosts exported", () => {
  test.each([
    ["DeployApproval", DeployApproval, "deploy_approval.sigil"],
    ["AccessGrant", AccessGrant, "access_grant.sigil"],
  ] as const)("%s", (_name, kind, file) => {
    expect(kind.schema()).toBe(readFileSync(join(DEPLOY_GATES, file), "utf8"));
  });
});

describe("schema() equals Go's Kind.Schema for the same kind", () => {
  // What test/testdata/gokinds prints: the same kinds, built with
  // policy.NewKind.
  let golden: Record<string, string>;

  beforeAll(() => {
    const run = Bun.spawnSync(["go", "run", "./bindings/typescript/test/testdata/gokinds"], { cwd: ROOT, stderr: "pipe" });
    if (run.exitCode !== 0) throw new Error(`go run gokinds failed:\n${run.stderr.toString()}`);
    golden = JSON.parse(run.stdout.toString()) as Record<string, string>;
  }, 300_000);

  test.each([
    ["AlertRouting", AlertRouting],
    ["Everything", Everything],
    ["Collecting", Collecting],
    ["Minimal", Minimal],
    ["Routing", Routing],
  ] as const)("%s", (name, kind) => {
    expect(golden[name]).toBeString();
    expect(kind.schema()).toBe(golden[name] as string);
  });
});

describe("schema() of an open decision", () => {
  test("prints `any` last, wherever anyReason stands among the reasons", () => {
    const schema = Routing.schema();
    expect(schema).toContain("decision block {\n  reason: any\n}\n");
    expect(schema).toContain('decision route {\n  reason: pinned | no_rule_matched | any\n  target: string = "default"\n}\n');
    expect(schema).toContain("precedence route: pinned > no_rule_matched\n");
    const first = decision("route", [anyReason, "pinned"]);
    expect(defineKind("K", { version: 1, inputs: {}, decisions: [first], default: first.reason("pinned") }).schema()).toContain(
      "decision route {\n  reason: pinned | any\n}\n",
    );
  });
});

describe.skipIf(!HAVE_WASM)("kinds with sigil.wasm", () => {
  let sigil: Sigil;
  const files = sigilFiles(DEPLOY_GATES);
  // Each kind's documents without its kind file. compile checks the whole
  // bundle, as Go's Kind.Load does, so a document of a kind nobody provides
  // fails it; each compile gets only its own kind's documents.
  const deployDocs = files.filter((f) => f.path.startsWith("platform/deploy/") || f.path.startsWith("teams/"));
  const accessDocs = files.filter((f) => f.path.startsWith("platform/access/") || f.path.startsWith("access/"));
  const sre = json(DEPLOY_GATES, "teams/payments/testdata/sre.json") as InputOf<typeof DeployApproval>;

  beforeAll(async () => {
    sigil = await Sigil.load(pathToFileURL(WASM));
  });

  test.each([
    ["AlertRouting", AlertRouting],
    ["DeployApproval", DeployApproval],
    ["AccessGrant", AccessGrant],
    ["Everything", Everything],
    ["Collecting", Collecting],
    ["Minimal", Minimal],
    ["Routing", Routing],
  ] as const)("the engine accepts %s's kind file", (_name, kind) => {
    expect(kind.check(sigil)).toEqual([]);
  });

  test("compile uses the kind's host functions and reads typed results", () => {
    using policy = DeployApproval.compile(sigil, files, { policy: "payments.production" });
    const res = policy.eval(sre);
    expect(res.error).toBeUndefined();
    expect(Approve.match(res)).toEqual({ bake: "15m" });
    expect(Approve.reason("payments_sre").is(res)).toBe(true);
    expect(Deny.match(res)).toBeUndefined();
  });

  test("compile adds the kind file when the files don't hold it", () => {
    using a = DeployApproval.compile(sigil, deployDocs, { policy: "payments.production" });
    using b = DeployApproval.compile(sigil, files, { policy: "payments.production" });
    expect(a.eval(sre)).toEqual(b.eval(sre));
  });

  test("a stale kind file fails the compile", () => {
    const stale = files.map((f) => (f.path === "deploy_approval.sigil" ? { ...f, source: f.source.replace("bake: duration = 1h", "bake: duration = 2h") } : f));
    expect(() => DeployApproval.compile(sigil, stale, { policy: "payments.production" })).toThrow(
      "deploy_approval.sigil declares kind DeployApproval, but not as this program defines it",
    );
  });

  test("options override the kind's host functions, and stubs replace both", () => {
    using overridden = DeployApproval.compile(sigil, files, {
      policy: "payments.production",
      functions: { split: () => ["ap"] },
    });
    expect(Deny.reason("no_rule_matched").is(overridden.eval(sre))).toBe(true);
    using stubbed = DeployApproval.compile(sigil, files, {
      policy: "payments.production",
      stubs: { split: { returns: ["eu", "us"] } },
    });
    expect(Approve.reason("payments_sre").is(stubbed.eval(sre))).toBe(true);
  });

  test("a collecting kind's results read with matchAll", () => {
    using policy = AccessGrant.compile(sigil, files, { policy: "access.main" });
    const res = policy.eval(json(DEPLOY_GATES, "access/testdata/team-member.json") as InputOf<typeof AccessGrant>);
    expect(Reader.matchAll(res).map((m) => m.reason)).toEqual(["team_member"]);
    expect(Deployer.matchAll(res)).toMatchObject([{ reason: "team_member", payload: { ttl: "8h" }, policy: "access.main" }]);
    expect(() => Reader.match(res)).toThrow("matchAll");
  });

  describe("an open decision", () => {
    const source = [
      "policy p: Routing@1",
      "",
      'when model == "sol" {',
      '  route(reason: fill_bedrock_quota, target: "bedrock")',
      "}",
      "",
      "when pinned {",
      '  route(reason: pinned, target: "azure")',
      "}",
      "",
      'when model == "banned" {',
      "  block(reason: not_for_this_tenant)",
      "}",
      "",
    ].join("\n");
    const compile = () => Routing.compile(sigil, [{ path: "p.sigil", source }], { policy: "p" });

    test("a policy declares a reason by using it, and the host reads it as a string", () => {
      using policy = compile();
      const res = policy.eval({ model: "sol", pinned: false });
      expect(res.error).toBeUndefined();
      expect(res.decision).toBe("route");
      expect(res.reason).toBe("fill_bedrock_quota");
      expect(Route.match(res)).toEqual({ target: "bedrock" });
      expect(Route.openReason("fill_bedrock_quota").is(res)).toBe(true);
      expect(Route.openReason("fill_azure_quota").is(res)).toBe(false);
      expect(Route.reason("pinned").is(res)).toBe(false);
      expect(Route.matchAll(res)).toEqual([{ payload: { target: "bedrock" }, reason: "fill_bedrock_quota", policy: "p", position: "p.sigil:4:3" }]);
    });

    test("a decision that declares no reason takes the policy's", () => {
      using policy = compile();
      const res = policy.eval({ model: "banned", pinned: false });
      expect(res.error).toBeUndefined();
      expect(Block.match(res)).toEqual({});
      expect(Block.openReason("not_for_this_tenant").is(res)).toBe(true);
      expect(res.reason).toBe("not_for_this_tenant");
    });

    test("a reason a policy declares ranks below every declared reason", () => {
      using policy = compile();
      const res = policy.eval({ model: "sol", pinned: true });
      expect(res.error).toBeUndefined();
      expect(Route.reason("pinned").is(res)).toBe(true);
      expect(Route.match(res)).toEqual({ target: "azure" });
    });

    test("the default names a declared reason", () => {
      using policy = compile();
      const res = policy.eval({ model: "other", pinned: false });
      expect(Route.reason("no_rule_matched").is(res)).toBe(true);
      expect(Route.match(res)).toEqual({ target: "default" });
    });

    test("a closed decision of the same shape still rejects a reason it doesn't declare", () => {
      const Closed = decision("route", ["pinned", "no_rule_matched"], { target: t.string.default("default") });
      const K = defineKind("Routing", { version: 1, inputs: { model: t.string, pinned: t.bool }, decisions: [Closed], default: Closed.reason("no_rule_matched") });
      const diags = sigil.check([K.file(), { path: "p.sigil", source: 'policy p: Routing@1\n\nwhen pinned {\n  route(reason: fill_bedrock_quota, target: "bedrock")\n}\n' }]);
      expect(diags.map((d) => d.message).join("\n")).toContain("fill_bedrock_quota");
    });
  });

  test("compile in the worker helper reads typed results too", async () => {
    const worker = new SigilWorker({
      wasm: pathToFileURL(WASM),
      functions: new URL("./host-functions.ts", import.meta.url),
      worker: () => new Worker(new URL("../src/worker-entry.ts", import.meta.url), { type: "module" }),
    });
    try {
      const policy = await DeployApproval.compile(worker, deployDocs, { policy: "payments.production", functions: ["split"] });
      const res = await policy.eval(sre);
      expect(Approve.match(res)).toEqual({ bake: "15m" });
      const access = await AccessGrant.compile(worker, accessDocs, { policy: "access.main" });
      const grants = await access.eval(json(DEPLOY_GATES, "access/testdata/team-member.json") as InputOf<typeof AccessGrant>);
      expect(() => Reader.match(grants)).toThrow("matchAll");
    } finally {
      worker.terminate();
    }
  });
});
