// Decisions and their reasons as typed handles, the twin of Go's
// policy.NewDecision: a kind declares them, and a host reads a result
// through them, getting a typed payload back instead of a bag of JSON.

import { SigilError } from "./errors.js";
import type { AnyType, Defaulted, Out } from "./schema.js";
import type { EvalEntry, EvalResult } from "./types.js";

/** A decision's payload fields: a type, or a type with its default. */
export type PayloadSpec = Record<string, AnyType | Defaulted<AnyType>>;

type FieldType<F> = F extends Defaulted<infer T> ? T : F;

/** A decision's payload as the module hands it back. */
export type PayloadOf<P extends PayloadSpec> = { -readonly [K in keyof P]: Out<FieldType<P[K]>> } & {};

/**
 * Among the reasons of {@link decision}, makes the decision open, the twin
 * of Go's policy.AnyReason: a policy may construct it with the declared
 * reasons or with any other name, `reason: no_rule_matched | any` in a
 * kind file.
 *
 *     const Route = decision("route", ["no_rule_matched", anyReason], { target: t.string.default("default") });
 *
 * `any` is a keyword of the language, so no reason can be called that.
 */
export const anyReason = "any";

/** The type of {@link anyReason}. */
export type AnyReason = typeof anyReason;

/**
 * The reasons a result of a decision can carry: the declared ones R, and
 * on an open decision any other string too. The declared reasons still
 * complete in an editor.
 */
export type ReasonOf<R extends string, O extends boolean> = O extends true ? R | (string & {}) : R;

/** One entry of an outcome, with its payload typed. */
export interface Matched<R extends string, P> {
  payload: P;
  reason: R;
  /** The policy whose rule produced it; undefined for the default. */
  policy: string | undefined;
  /** The rule's position, `file:line:column`; undefined for the default. */
  position: string | undefined;
}

/**
 * How a kind's results read, which the kind attaches to each result so a
 * decision handle can tell a single outcome from a collection.
 */
export interface ResultShape {
  collect: boolean;
  /** A collecting kind with precedence: its outcome is the top rank. */
  ranked: boolean;
}

const SHAPE = Symbol.for("@spechtlabs/sigil.resultShape");

/** @internal Marks a result with the shape of the kind that produced it. */
export function markResult<T extends EvalResult>(res: T, shape: ResultShape | undefined): T {
  if (shape !== undefined) Object.defineProperty(res, SHAPE, { value: shape, enumerable: false });
  return res;
}

/**
 * A reason of one decision, `approve.release_manager` in a kind file: what
 * a kind ranks, picks as its default, or marks exclusive, and what a host
 * checks a result for.
 */
export class Outcome<D extends string = string, R extends string = string> {
  constructor(
    readonly decision: D,
    readonly reason: R,
  ) {}

  /**
   * Whether the result's outcome is exactly one entry, of this decision
   * with this reason. A failed evaluation's result holds the kind's
   * fallback, so check `error` first. Throws on an unranked collecting
   * kind's result, whose outcome has no single entry to compare.
   */
  is(res: EvalResult | undefined): boolean {
    if (res === undefined) return false;
    single(res, "is");
    const e = res.outcome[0];
    return res.outcome.length === 1 && e?.decision === this.decision && e.reason === this.reason;
  }

  toString(): string {
    return `${this.decision}.${this.reason}`;
  }
}

/**
 * A decision: its name, its declared reasons, its payload fields, and
 * whether it's open. Declare one with {@link decision}.
 */
export class Decision<N extends string = string, R extends string = string, P extends PayloadSpec = PayloadSpec, O extends boolean = boolean> {
  /**
   * Whether the decision was declared with {@link anyReason}, so that
   * policies may construct it with reasons it doesn't declare.
   */
  readonly open: O;

  /**
   * @param reasons The declared reasons, without {@link anyReason}.
   * @param open Whether policies may use other reasons too; closed when left out.
   */
  constructor(
    readonly name: N,
    readonly reasons: readonly R[],
    readonly payload: P,
    open?: O,
  ) {
    this.open = (open ?? false) as O;
  }

  /**
   * One of the decision's declared reasons, as a handle. A reason the
   * decision doesn't declare is a type error, and throws at run time.
   * That holds for an open decision too: {@link openReason} names a
   * reason a policy declares.
   */
  reason<const X extends R>(name: X): Outcome<N, X> {
    if (!this.reasons.includes(name)) {
      let help = `${this.name} declares: ${this.reasons.join(", ")}`;
      if (this.open) {
        help = this.reasons.length === 0 ? `${this.name} declares none` : help;
        help += "; openReason names a reason a policy declares";
      }
      throw new SigilError(`decision ${this.name} has no reason ${JSON.stringify(name)}`, {
        help: didYouMean(name, this.reasons) + help,
      });
    }
    return new Outcome(this.name, name);
  }

  /**
   * A reason of an open decision that the decision doesn't have to
   * declare, as a handle: one a policy declares by using it. It's for
   * code that knows a policy's reasons, such as a test. Nothing checks the
   * name against a list, so a misspelled one compares with no result;
   * prefer {@link reason} for the reasons the decision declares. A kind
   * names only declared reasons: {@link defineKind} rejects the handle of
   * an undeclared one in `default`, `conflict`, `reasonPrecedence` and
   * `exclusive`.
   *
   * On a closed decision it's a type error, and throws at run time. It
   * also throws when name isn't a plain identifier, which is all a policy
   * can write.
   */
  openReason<const X extends string>(this: Decision<N, R, P, true>, name: X): Outcome<N, X> {
    if (!this.open) {
      throw new SigilError(`decision ${this.name} isn't open, so it has no reason beyond the ones it declares`, {
        help: "declare it with anyReason, or use reason",
      });
    }
    if (!isIdent(name)) {
      throw new SigilError(`decision ${this.name}: ${JSON.stringify(name)} can't be a reason`, {
        help: "a reason is a plain identifier, not a keyword",
      });
    }
    return new Outcome(this.name, name);
  }

  /**
   * The payload, when the result's outcome is exactly one entry of this
   * decision, and undefined otherwise. A failed evaluation's result holds
   * the kind's fallback, so check `error` first. Throws on an unranked
   * collecting kind's result; use {@link matchAll} there.
   */
  match(res: EvalResult | undefined): PayloadOf<P> | undefined {
    if (res === undefined) return undefined;
    single(res, "match");
    const e = res.outcome[0];
    if (res.outcome.length !== 1 || e?.decision !== this.name) return undefined;
    return (e.payload ?? {}) as PayloadOf<P>;
  }

  /**
   * Every entry of this decision in the result's outcome, in outcome
   * order: how a collecting kind, which can grant a decision more than
   * once, is read. On an open decision an entry's reason is any string a
   * policy wrote.
   */
  matchAll(res: EvalResult | undefined): Matched<ReasonOf<R, O>, PayloadOf<P>>[] {
    if (res === undefined) return [];
    return res.outcome
      .filter((e: EvalEntry) => e.decision === this.name)
      .map((e) => ({
        payload: (e.payload ?? {}) as PayloadOf<P>,
        reason: e.reason as ReasonOf<R, O>,
        policy: e.policy,
        position: e.position,
      }));
  }

  toString(): string {
    return this.name;
  }
}

/**
 * Declares a decision: its name, its reasons, and its payload fields in
 * declaration order.
 *
 *     const Notify = decision("notify", ["routine", "unrouted"], { channel: t.string.default("#alerts") });
 *
 * With {@link anyReason} among the reasons the decision is open: a policy
 * may also construct it with a reason of its own, and using a reason is
 * what declares it. That suits a host that only records the reason, such
 * as a router that writes it to a trace, and reads it as a string. The
 * reasons listed next to anyReason are still declared: only they can be
 * ranked, made the default or the conflict outcome, or named in an
 * exclusive set.
 *
 *     const Route = decision("route", ["pinned", "no_rule_matched", anyReason], { target: t.string.default("default") });
 */
export function decision<const N extends string, const R extends readonly string[], const P extends PayloadSpec = {}>(
  name: N,
  reasons: R,
  payload?: P,
): Decision<N, Exclude<R[number], AnyReason>, P, IsOpen<R[number]>> {
  type Declared = Exclude<R[number], AnyReason>;
  const declared = reasons.filter((r): r is Declared => r !== anyReason);
  const open = declared.length !== reasons.length;
  return new Decision(name, declared, (payload ?? {}) as P, open as IsOpen<R[number]>);
}

// Whether a list of these reasons opens the decision. Reasons that aren't
// literals, a plain string[], may or may not hold anyReason.
type IsOpen<R extends string> = string extends R ? boolean : AnyReason extends R ? true : false;

/** The shape of a name: letters, digits and underscores, not starting with a digit. */
export const IDENT = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** @internal The language's keywords, as internal/token spells them. */
export const KEYWORDS: ReadonlySet<string> = new Set([
  "policy",
  "module",
  "use",
  "as",
  "param",
  "let",
  "pub",
  "when",
  "assert",
  "match",
  "if",
  "kind",
  "version",
  "type",
  "input",
  "fn",
  "enum",
  "decision",
  "precedence",
  "collect",
  "default",
  "conflict",
  "and",
  "or",
  "xor",
  "not",
  "in",
  "all",
  "any",
  "filter",
  "one",
  "exclusive",
  "has",
  "like",
  "matches",
  "present",
  "true",
  "false",
  "outcome",
]);

/** Whether name is a plain identifier: the right shape, and not a keyword. */
export function isIdent(name: string): boolean {
  return IDENT.test(name) && !KEYWORDS.has(name);
}

// Throws for a result whose outcome isn't one decision: an unranked
// collecting kind's. Without the kind's mark, `collect` alone says so.
function single(res: EvalResult, method: string): void {
  const shape = (res as unknown as Record<symbol, ResultShape | undefined>)[SHAPE];
  const unranked = shape === undefined ? res.collect === true : shape.collect && !shape.ranked;
  if (unranked) {
    throw new SigilError(`${method} on a collecting kind's result, which has no single outcome; read it with matchAll`, {
      help: "a collecting kind applies every decision that fired; with precedence, the top rank reads with match",
    });
  }
}

/** A did-you-mean for a misspelled name, or nothing. */
export function didYouMean(name: string, names: readonly string[]): string {
  let best: string | undefined;
  let bestDistance = Math.max(2, Math.floor(name.length / 3)) + 1;
  for (const candidate of names) {
    const d = distance(name, candidate);
    if (d < bestDistance) {
      best = candidate;
      bestDistance = d;
    }
  }
  return best === undefined ? "" : `did you mean ${JSON.stringify(best)}? `;
}

function distance(a: string, b: string): number {
  const row = Array.from({ length: b.length + 1 }, (_, i) => i);
  for (let i = 1; i <= a.length; i++) {
    let prev = row[0] ?? 0;
    row[0] = i;
    for (let j = 1; j <= b.length; j++) {
      const cur = row[j] ?? 0;
      row[j] = Math.min(cur + 1, (row[j - 1] ?? 0) + 1, prev + (a[i - 1] === b[j - 1] ? 0 : 1));
      prev = cur;
    }
  }
  return row[b.length] ?? 0;
}
