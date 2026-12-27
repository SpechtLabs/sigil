// The kind builder without the module: validation, the constant
// formatting schema() relies on, duration helpers, decision handles and
// the types InputOf derives.

import { describe, expect, test } from "bun:test";

import {
  anyReason,
  decision,
  defineKind,
  duration,
  enumType,
  fn,
  type InputOf,
  type KindSpec,
  ms,
  type Outcome,
  SigilError,
  struct,
  t,
  toMs,
} from "../src/index.js";
import type { EvalResult } from "../src/index.js";
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { isIdent, KEYWORDS, markResult } from "../src/decision.js";
import { formatFloat, goQuote } from "../src/schema.js";
import { snakeCase } from "../src/kind.js";
import { ROOT } from "./fixtures.js";
import { A, Block, Collecting, Route } from "./kinds/coverage.js";
import { AlertRouting, Drop, Notify, Page } from "./kinds/examples.js";

const Ok = decision("ok", ["yes", "no"], { note: t.string.default("") });
const Bare = decision("bare", ["only"], { target: t.string });
const Empty = decision("empty", []);

function problems(name: string, spec: KindSpec): string {
  try {
    defineKind(name, spec);
  } catch (err) {
    expect(err).toBeInstanceOf(SigilError);
    return (err as Error).message;
  }
  throw new Error("defineKind didn't throw");
}

describe("defineKind validation", () => {
  test.each([
    ["a name that isn't an identifier", "Bad Name", { version: 1, inputs: {}, decisions: [Ok], default: Ok.reason("yes") }, `kind name "Bad Name" isn't an identifier`],
    ["version 0", "K", { version: 0, inputs: {}, decisions: [Ok], default: Ok.reason("yes") }, "version 0 isn't a whole number from 1"],
    ["accepts above the version", "K", { version: 1, accepts: 2, inputs: {}, decisions: [Ok], default: Ok.reason("yes") }, "accepts 2 isn't from 1 to the version, 1"],
    ["no decisions", "K", { version: 1, inputs: {} }, "the kind declares no decisions"],
    ["decisions and collect", "K", { version: 1, inputs: {}, decisions: [Ok], collect: [Bare], default: Ok.reason("yes") }, "the kind sets both decisions and collect"],
    ["a collect one kind without a default", "K", { version: 1, inputs: {}, decisions: [Ok] }, "a `collect one` kind needs a default"],
    ["a default with a required field", "K", { version: 1, inputs: {}, decisions: [Bare], default: Bare.reason("only") }, "default bare.only: payload field target has no default"],
    ["a default of another decision", "K", { version: 1, inputs: {}, decisions: [Ok], default: Bare.reason("only") }, "default bare.only: decision bare isn't one of the kind's"],
    ["conflict on a collecting kind", "K", { version: 1, inputs: {}, collect: [Ok], conflict: Ok.reason("no") }, "conflict is for a `collect one` kind"],
    ["precedence on a collect one kind", "K", { version: 1, inputs: {}, decisions: [Ok], precedence: [Ok], default: Ok.reason("yes") }, "precedence is for a collecting kind"],
    ["precedence missing a decision", "K", { version: 1, inputs: {}, collect: [Ok, Bare], precedence: [Ok] }, "precedence must list every decision of the kind once"],
    ["a decision declared twice", "K", { version: 1, inputs: {}, decisions: [Ok, Ok], default: Ok.reason("yes") }, "decision ok is declared twice"],
    ["an incomplete reason ranking", "K", { version: 1, inputs: {}, decisions: [Ok], reasonPrecedence: [[Ok.reason("yes")]], default: Ok.reason("yes") }, "reasonPrecedence ok must name every reason of ok once"],
    ["a ranking mixing decisions", "K", { version: 1, inputs: {}, decisions: [Ok, Bare], reasonPrecedence: [[Ok.reason("yes"), Bare.reason("only"), Ok.reason("no")]], default: Ok.reason("yes") }, "reasonPrecedence ok: reason only belongs to decision bare"],
    ["a decision ranked twice", "K", { version: 1, inputs: {}, decisions: [Ok], reasonPrecedence: [Ok, Ok], default: Ok.reason("yes") }, "reasonPrecedence ranks ok twice"],
    ["a closed decision without reasons", "K", { version: 1, inputs: {}, collect: [Empty] }, "decision empty declares no reasons"],
    // A kind names only the reasons it declares, on an open decision too,
    // where a policy may name any.
    ["a default with a reason an open decision doesn't declare", "K", { version: 1, inputs: {}, decisions: [Block], default: Block.openReason("no_rule_matched") }, "default block.no_rule_matched: decision block has no reason no_rule_matched (a kind names only the reasons it declares; declare it, like `reason: no_rule_matched | any`)"],
    ["a conflict with a reason an open decision doesn't declare", "K", { version: 1, inputs: {}, decisions: [Route], default: Route.reason("no_rule_matched"), conflict: Route.openReason("conflicting_rules") }, "conflict route.conflicting_rules: decision route has no reason conflicting_rules (a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | conflicting_rules | any`)"],
    ["a ranking with a reason an open decision doesn't declare", "K", { version: 1, inputs: {}, decisions: [Route], reasonPrecedence: [[Route.reason("pinned"), Route.openReason("overflow"), Route.reason("no_rule_matched")]], default: Route.reason("no_rule_matched") }, "reasonPrecedence route must name every reason of route once (route declares: pinned, no_rule_matched; a kind names only the reasons it declares, and a reason a policy declares ranks below all of them)"],
    ["an incomplete ranking of an open decision", "K", { version: 1, inputs: {}, decisions: [Route], reasonPrecedence: [[Route.reason("pinned")]], default: Route.reason("no_rule_matched") }, "reasonPrecedence route must name every reason of route once"],
    ["an exclusive set with a reason an open decision doesn't declare", "K", { version: 1, inputs: {}, decisions: [Block, Route], exclusive: [[Block, Route.openReason("overflow")]], default: Route.reason("no_rule_matched") }, "exclusive route.overflow: decision route has no reason overflow (a kind names only the reasons it declares; declare it, like `reason: pinned | no_rule_matched | overflow | any`)"],
    ["an exclusive set of one", "K", { version: 1, inputs: {}, collect: [Ok], exclusive: [[Ok]] }, "an exclusive set names at least two outcomes"],
    ["two types of one name", "K", { version: 1, inputs: { a: struct("T", {}), b: struct("T", { x: t.int }) }, decisions: [Ok], default: Ok.reason("yes") }, "two different types are both named T"],
    ["an enum without values", "K", { version: 1, inputs: { e: enumType("E", []) }, decisions: [Ok], default: Ok.reason("yes") }, "enum E declares no values"],
    ["an optional function result", "K", { version: 1, inputs: {}, functions: { f: fn([], t.optional(t.int)) }, decisions: [Ok], default: Ok.reason("yes") }, "function f: the result can't be optional"],
    ["a `none` default", "K", { version: 1, inputs: {}, decisions: [decision("d", ["r"], { x: t.optional(t.int).default(null) })], default: decision("d", ["r"]).reason("r") }, "`none` isn't a constant"],
    ["a timestamp default", "K", { version: 1, inputs: {}, decisions: [decision("d", ["r"], { at: t.timestamp.default(new Date()) })], default: decision("d", ["r"]).reason("r") }, "a timestamp field can't have a default"],
    ["an invalid duration default", "K", { version: 1, inputs: {}, decisions: [decision("d", ["r"], { x: t.duration.default("1.5h") })], default: decision("d", ["r"]).reason("r") }, 'invalid duration "1.5h"'],
    ["an enum default outside the enum", "K", { version: 1, inputs: {}, decisions: [decision("d", ["r"], { x: enumType("E", ["a"]).default("b" as "a") })], default: decision("d", ["r"]).reason("r") }, `"b" isn't a constant of type E`],
  ] as [string, string, KindSpec, string][])("%s", (_case, name, spec, want) => {
    expect(problems(name, spec)).toContain(want);
  });

  test("a closed decision's undeclared reason keeps its message", () => {
    const msg = problems("K", { version: 1, inputs: {}, decisions: [Ok], exclusive: [[Ok, Bare.reason("only")]], default: decision("ok", ["maybe"]).reason("maybe") });
    expect(msg).toContain("  default ok.maybe: decision ok has no reason maybe\n");
  });

  test("an open decision may declare no reasons", () => {
    const K = defineKind("K", { version: 1, inputs: {}, collect: [Block] });
    expect(K.schema()).toContain("decision block {\n  reason: any\n}\n");
  });

  test("lists every problem at once", () => {
    const msg = problems("Bad Name", { version: 0, inputs: {}, decisions: [Ok] });
    expect(msg).toStartWith("defineKind(Bad Name): invalid kind:\n");
    expect(msg.split("\n")).toHaveLength(5);
  });
});

describe("constant formatting", () => {
  test.each([
    ["plain", "#alerts", '"#alerts"'],
    ["quotes and backslashes", 'a "b" \\c', '"a \\"b\\" \\\\c"'],
    ["the short escapes", "\x07\b\f\n\r\t\v", '"\\a\\b\\f\\n\\r\\t\\v"'],
    ["other control characters", "\x00\x1f\x7f", '"\\x00\\x1f\\x7f"'],
    ["printable Unicode", "é✓😀", '"é✓😀"'],
    ["unprintable Unicode", "  \u{e0001}", '"\\u00a0\\u2028\\U000e0001"'],
    ["a lone surrogate", "\ud800", '"�"'],
  ])("goQuote: %s", (_name, s, want) => {
    expect(goQuote(s)).toBe(want);
  });

  test.each([
    [0, "0.0"],
    [-0, "-0.0"],
    [2, "2.0"],
    [0.5, "0.5"],
    [-1.25, "-1.25"],
    [1e21, "1000000000000000000000.0"],
    [1.5e-7, "0.00000015"],
    [123456.789, "123456.789"],
    [0.1 + 0.2, "0.30000000000000004"],
  ])("formatFloat(%p) is %p", (v, want) => {
    expect(formatFloat(v)).toBe(want);
  });

  test.each([
    ["AlertRouting", "alert_routing"],
    ["DeployApproval", "deploy_approval"],
    ["HTTPGate", "http_gate"],
    ["Minimal", "minimal"],
  ])("snakeCase(%p) is %p", (name, want) => {
    expect(snakeCase(name)).toBe(want);
  });
});

describe("durations", () => {
  test.each([
    ["90m", "1h30m", 5_400_000],
    ["1h30m", "1h30m", 5_400_000],
    ["2d", "2d", 172_800_000],
    ["36h", "1d12h", 129_600_000],
    ["1500ms", "1s500ms", 1_500],
    ["0s", "0s", 0],
    ["", "0s", 0],
  ])("%p", (text, canonical, milliseconds) => {
    expect(duration(text)).toBe(canonical);
    expect(toMs(text)).toBe(milliseconds);
    expect(ms(milliseconds)).toBe(canonical);
  });

  test.each([
    ["1.5h", "units are d, h, m, s and ms"],
    ["1h1h", "each unit may appear once"],
    ["30m1h", "write the largest unit first"],
    ["5", "units are d, h, m, s and ms"],
    ["1us", "units are d, h, m, s and ms"],
    ["-1h", "units are d, h, m, s and ms"],
    ["106752d", "at most about 292 years"],
  ])("rejects %p", (text, help) => {
    try {
      toMs(text);
      throw new Error("toMs didn't throw");
    } catch (err) {
      expect(err).toBeInstanceOf(SigilError);
      expect((err as SigilError).message).toBe(`invalid duration ${JSON.stringify(text)}`);
      expect((err as SigilError).help).toContain(help);
    }
  });

  test.each([[-1], [1.5], [Number.NaN], [1e13]])("ms(%p) throws", (v) => {
    expect(() => ms(v)).toThrow(SigilError);
  });
});

describe("decision handles", () => {
  const result = (outcome: EvalResult["outcome"], extra: Partial<EvalResult> = {}): EvalResult => ({
    policy: "p",
    outcome,
    trace: [],
    ...extra,
  });
  const paged = result([{ decision: "page", reason: "sustained", payload: { target: "oncall-checkout" } }]);
  const dropped = result([{ decision: "drop", reason: "muted" }]);

  test("match returns the payload of a single outcome of the decision", () => {
    expect(Page.match(paged)).toEqual({ target: "oncall-checkout" });
    expect(Page.match(dropped)).toBeUndefined();
    expect(Drop.match(dropped)).toEqual({});
    expect(Page.match(undefined)).toBeUndefined();
    expect(Page.match(result([]))).toBeUndefined();
  });

  test("is compares decision and reason", () => {
    expect(Page.reason("sustained").is(paged)).toBe(true);
    expect(Page.reason("critical_alert").is(paged)).toBe(false);
    expect(Notify.reason("unrouted").is(paged)).toBe(false);
    expect(Notify.reason("unrouted").is(undefined)).toBe(false);
  });

  test("a misspelled reason is a type error and throws with a hint", () => {
    // @ts-expect-error: page has no reason sustaned
    expect(() => Page.reason("sustaned")).toThrow('decision page has no reason "sustaned"');
    try {
      // @ts-expect-error: page has no reason sustaned
      Page.reason("sustaned");
    } catch (err) {
      expect((err as SigilError).help).toBe('did you mean "sustained"? page declares: critical_alert, sustained');
    }
  });

  test("an unranked collecting kind's result reads with matchAll only", () => {
    const res = markResult(
      result(
        [
          { decision: "a", reason: "r1" },
          { decision: "b", reason: "x", payload: { weight: 2 } },
          { decision: "a", reason: "r2", policy: "p", position: "p.sigil:3:3" },
        ],
        { collect: true },
      ),
      { collect: true, ranked: false },
    );
    expect(() => A.match(res)).toThrow("match on a collecting kind's result");
    expect(() => A.reason("r1").is(res)).toThrow("is on a collecting kind's result");
    expect(A.matchAll(res)).toEqual([
      { payload: {}, reason: "r1", policy: undefined, position: undefined },
      { payload: {}, reason: "r2", policy: "p", position: "p.sigil:3:3" },
    ]);
    // Without the kind's mark, `collect` alone makes it unranked.
    expect(() => A.match(result([], { collect: true }))).toThrow(SigilError);
  });

  test("a ranked collecting kind's single top entry matches", () => {
    const res = markResult(result([{ decision: "a", reason: "r2" }], { collect: true }), { collect: true, ranked: true });
    expect(A.match(res)).toEqual({});
    expect(A.reason("r2").is(res)).toBe(true);
    void Collecting;
  });

  test("anyReason opens a decision, wherever it stands among the reasons", () => {
    expect(anyReason).toBe("any");
    expect([Route.open, Block.open, Page.open]).toEqual([true, true, false]);
    expect(Route.reasons).toEqual(["pinned", "no_rule_matched"]);
    expect(Block.reasons).toEqual([]);
    const first = decision("route", [anyReason, "pinned"]);
    expect(first.open).toBe(true);
    expect(first.reasons).toEqual(["pinned"]);
    const listed: string[] = ["pinned", "any"];
    expect(decision("route", listed).open).toBe(true);
  });

  test.each([
    ["an undeclared reason", () => Route.reason("fill_bedrock_quota" as "pinned"), 'decision route has no reason "fill_bedrock_quota"', "route declares: pinned, no_rule_matched; openReason names a reason a policy declares"],
    ["a typo", () => Route.reason("pined" as "pinned"), 'decision route has no reason "pined"', 'did you mean "pinned"? route declares: pinned, no_rule_matched; openReason names a reason a policy declares'],
    ["a decision that declares none", () => Block.reason("sandbox" as never), 'decision block has no reason "sandbox"', "block declares none; openReason names a reason a policy declares"],
  ] as [string, () => unknown, string, string][])("reason stays strict on an open decision: %s", (_case, call, message, help) => {
    expect(Route.reason("pinned").toString()).toBe("route.pinned");
    try {
      call();
    } catch (err) {
      expect(err).toBeInstanceOf(SigilError);
      expect((err as SigilError).message).toBe(message);
      expect((err as SigilError).help).toBe(help);
      return;
    }
    throw new Error("reason didn't throw");
  });

  test("openReason names any reason a policy can write", () => {
    expect(`${Route.openReason("fill_bedrock_quota")}`).toBe("route.fill_bedrock_quota");
    expect(`${Route.openReason("pinned")}`).toBe("route.pinned");
    expect(`${Block.openReason("sandbox")}`).toBe("block.sandbox");
    const res = result([{ decision: "route", reason: "fill_bedrock_quota", payload: { target: "bedrock" } }]);
    expect(Route.openReason("fill_bedrock_quota").is(res)).toBe(true);
    expect(Route.openReason("fill_azure_quota").is(res)).toBe(false);
    expect(Route.matchAll(res).map((m) => m.reason)).toEqual(["fill_bedrock_quota"]);
  });

  test.each([
    // @ts-expect-error: page isn't open
    ["a closed decision", () => Page.openReason("sustained"), "decision page isn't open, so it has no reason beyond the ones it declares", "declare it with anyReason, or use reason"],
    ["a keyword", () => Route.openReason("any"), 'decision route: "any" can\'t be a reason', "a reason is a plain identifier, not a keyword"],
    ["text", () => Route.openReason("fill the quota"), 'decision route: "fill the quota" can\'t be a reason', "a reason is a plain identifier, not a keyword"],
    ["nothing", () => Block.openReason(""), 'decision block: "" can\'t be a reason', "a reason is a plain identifier, not a keyword"],
  ] as [string, () => unknown, string, string][])("openReason throws for %s", (_case, call, message, help) => {
    try {
      call();
    } catch (err) {
      expect(err).toBeInstanceOf(SigilError);
      expect((err as SigilError).message).toBe(message);
      expect((err as SigilError).help).toBe(help);
      return;
    }
    throw new Error("openReason didn't throw");
  });

  test("isIdent refuses exactly the engine's keywords", () => {
    // internal/token spells each keyword once, as `KwAny: "any",`.
    const token = readFileSync(join(ROOT, "internal", "token", "token.go"), "utf8");
    const keywords = [...token.matchAll(/^\tKw[A-Za-z]+:\s+"([a-z]+)",$/gm)].map((m) => m[1] as string);
    expect(keywords.length).toBeGreaterThan(30);
    expect(keywords).toContain("any");
    expect([...KEYWORDS].sort()).toEqual(keywords.sort());
    for (const k of keywords) expect([k, isIdent(k)]).toEqual([k, false]);
    for (const word of ["pinned", "When", "anything", "_", "a1"]) expect([word, isIdent(word)]).toEqual([word, true]);
    for (const word of ["", "1a", "a-b", "a b"]) expect([word, isIdent(word)]).toEqual([word, false]);
  });

  test("names and reasons read back", () => {
    expect(Page.name).toBe("page");
    expect(Page.reasons).toEqual(["critical_alert", "sustained"]);
    expect(`${Page.reason("sustained")}`).toBe("page.sustained");
    expect(`${Page}`).toBe("page");
  });
});

describe("types", () => {
  test("InputOf is what a host passes", () => {
    const input: InputOf<typeof AlertRouting> = {
      alert: { name: "HighErrorRate", severity: "critical", labels: { env: "production" }, firing_for: "12m" },
      team: { name: "checkout", oncall: "oncall-checkout", channel: "#checkout" },
    };
    // @ts-expect-error: loud isn't a Severity
    const bad: InputOf<typeof AlertRouting>["alert"]["severity"] = "loud";
    expect(input.alert.severity).toBe("critical");
    void bad;
  });

  test("optional fields may be left out, and timestamps take a Date", () => {
    const K = defineKind("Opt", {
      version: 1,
      inputs: { at: t.timestamp, who: t.optional(t.string), tags: t.list(t.string) },
      decisions: [Ok],
      default: Ok.reason("yes"),
    });
    const a: InputOf<typeof K> = { at: new Date(0), tags: [] };
    const b: InputOf<typeof K> = { at: "2026-09-30T12:00:00Z", who: null, tags: ["x"] };
    // @ts-expect-error: tags is required
    const c: InputOf<typeof K> = { at: new Date(0) };
    expect([a, b, c]).toHaveLength(3);
  });

  test("host function implementations are typed from the declaration", () => {
    fn([t.string, t.int], t.list(t.string), (s, n) => s.repeat(n).split(""));
    // @ts-expect-error: the result must be a list of strings
    fn([t.string], t.list(t.string), (s) => s.length);
    expect(true).toBe(true);
  });

  test("an open decision's reasons are its declared ones or any string", () => {
    type Equal<X, Y> = (<T>() => T extends X ? 1 : 2) extends <T>() => T extends Y ? 1 : 2 ? true : false;
    const open: Equal<typeof Route.open, true> = true;
    const closed: Equal<typeof Page.open, false> = true;
    const declared: Equal<(typeof Route.reasons)[number], "pinned" | "no_rule_matched"> = true;
    const none: Equal<(typeof Block.reasons)[number], never> = true;
    // A closed decision's entries keep the declared reasons as their type.
    const closedReason: Equal<ReturnType<typeof Page.matchAll>[number]["reason"], "critical_alert" | "sustained"> = true;
    // An open decision's take any string, and still complete the declared ones.
    const openReason: Equal<ReturnType<typeof Route.matchAll>[number]["reason"], "pinned" | "no_rule_matched" | (string & {})> = true;
    const fromPolicy: ReturnType<typeof Route.matchAll>[number]["reason"] = "fill_bedrock_quota";
    // @ts-expect-error: a closed decision's entry has a declared reason
    const notDeclared: ReturnType<typeof Page.matchAll>[number]["reason"] = "fill_bedrock_quota";
    // @ts-expect-error: reason stays strict on an open decision
    expect(() => Route.reason("fill_bedrock_quota")).toThrow(SigilError);
    // @ts-expect-error: block declares no reason
    expect(() => Block.reason("sandbox")).toThrow(SigilError);
    // @ts-expect-error: any is the open list, not a reason
    expect(() => Route.reason("any")).toThrow(SigilError);
    // @ts-expect-error: ok isn't open
    expect(() => Ok.openReason("maybe")).toThrow(SigilError);
    // The handle keeps the name it was given.
    const handle: Outcome<"route", "fill_bedrock_quota"> = Route.openReason("fill_bedrock_quota");
    // A list that isn't written out may or may not hold anyReason.
    const listed: string[] = ["pinned"];
    const unknown: Equal<ReturnType<typeof decision<"route", string[]>>["open"], boolean> = true;
    expect(decision("route", listed).open).toBe(false);
    expect([open, closed, declared, none, closedReason, openReason, unknown]).toEqual([true, true, true, true, true, true, true]);
    expect([fromPolicy, notDeclared, `${handle}`]).toEqual(["fill_bedrock_quota", "fill_bedrock_quota", "route.fill_bedrock_quota"]);
  });

  test("payload types come from the decision", () => {
    const payload = Page.match(undefined);
    const target: string | undefined = payload?.target;
    // @ts-expect-error: page has no channel
    void payload?.channel;
    expect(target).toBeUndefined();
  });
});
