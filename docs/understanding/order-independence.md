---
title: Why rule order never matters
icon: mdi:sort-variant-off
createTime: 2026/09/24 22:30:00
permalink: /understanding/order-independence/
---

In most YAML rule engines, the first matching rule wins. That sounds simple until two teams edit the same file, one of them adds an approve rule near the top, and a deny rule further down stops firing. Nobody changed the deny rule; its position changed what it meant.

Sigil removes that failure mode. Every `when` block gets evaluated, independently and in no particular order, and the highest-precedence decision among all that fire wins. Moving a rule up or down in a file never changes the outcome.

One construct is ordered on purpose: the arms inside a single `match` block are tried top to bottom. That's the only place in the language where source order decides, and [Why `match` is ordered](#why-match-is-ordered) explains what it's for and how far it reaches.

## How a result gets picked

```mermaid
flowchart LR
  A[Input] --> B[Evaluate every<br/>when block]
  B --> C{Any candidates?}
  C -- yes --> D[Pick highest<br/>precedence]
  C -- no --> E[Kind default]
  D --> F[Result + trace]
  E --> F
```

Each decision constructor that evaluation reaches becomes a _candidate_, carrying its decision name, reason, payload and source position. After every block has run, the evaluator looks at the kind's `precedence` declaration and picks the candidate whose decision ranks highest. With `precedence deny > review > approve`, one `deny` beats any number of `approve`s.

If nothing fires, the kind's `default` applies. For most kinds that's a deny, so an input nobody wrote a rule for fails closed.

Here's what that looks like in the deploy gate used throughout these docs. The platform's guardrails deny a deploy that isn't eligible, and its production policy approves critical services for release managers. Condensed into one file, the two rules are:

```sigil
policy deploy.gate: DeployApproval@1

use deploy.common.{cleared, eligible}

when not eligible {
  deny(reason: not_eligible)
}

when cleared {
  when service.tier == critical
    and "release_manager" in actor.roles {
    approve(reason: release_manager)
  }
}
```

A release manager shipping a service that isn't managed by Argo CD produces two candidates, `deny(reason: not_eligible)` and `approve(reason: release_manager)`. Deny wins. Swap the two blocks and deny still wins, because the file order was never consulted.

## Nesting is conjunction, not sequence

A nested `when` fires only if every enclosing condition holds. The inner block above is shorthand for `cleared and service.tier == critical and ...`. Nesting exists to avoid repeating shared conditions, not to express "check this first, then that". Nothing short-circuits across blocks, and a decision reached in one block doesn't stop evaluation of the others.

That also means decisions don't `return`: the host acts on the winner after evaluation finishes. See [Constructors, not calls](/understanding/decisions/#constructors-not-calls).

## Why there's no `else`

`else` only makes sense relative to something that came before it, which quietly reintroduces order. Worse, it hides the negated condition. A reader has to scroll up to learn what `else` means, and a later edit to the `if` changes the `else` without touching it.

Sigil asks you to write the negation out:

```sigil
when eligible {
  review(reason: service_owner, approvers: approvers)
}

when not eligible {
  deny(reason: not_eligible)
}
```

It costs one line. In exchange, each block states its full condition, a reviewer can read any block in isolation, and a diff that changes `eligible` visibly affects both.

## Why `match` is ordered

Writing the negation out works for two cases. It stops working for a list of cases over one value, where a specific case has to come before a general one. Take three cases over a service's name, written as independent rules:

```sigil
when service.name == "payments-ledger" {
  review(reason: service_owner, approvers: ["payments-leads"])
}

when service.name like "payments-*" and service.name != "payments-ledger" {
  approve(reason: payments_sre, bake: 15m)
}

when not service.name like "payments-*" {
  deny(reason: not_eligible)
}
```

Every rule has to exclude the cases before it, by hand.
With ten cases the last rule negates nine conditions, and adding a case means editing every rule after it.
A negation that's slightly wrong leaves a gap or an overlap that only shows for some inputs.
Precedence doesn't help either, because the cases often construct the same decision.

A `match` writes the list once:

```sigil
match service.name {
  "payments-ledger" => review(reason: service_owner, approvers: ["payments-leads"])
  like "payments-*" => approve(reason: payments_sre, bake: 15m)
  _ => deny(reason: not_eligible)
}
```

The arms are tried top to bottom, and only the first one that fits applies.
That is first-match, the thing this page argues against, so its reach is kept small:

- **Order decides inside one `match` block and nowhere else.** The failure this page opens with needs a long file and two teams who don't see each other's rules. The arms of a match sit in one block over one subject, and a change to their order is a diff inside that block.
- **A match can't reach outside itself.** It doesn't stop any other rule. What its arm constructs is a candidate, and the kind's precedence ranks it against every other candidate. A guardrail's deny still beats an approve from a match, wherever the two are written.
- **Everything around a match stays unordered.** Two `match` blocks, a `match` and a `when`, invocations and files don't depend on their order. Moving a whole match changes nothing.
- **The trace names the arm.** A candidate from a match carries the condition `match service.name { like "payments-*" }`, so the answer to "why this one" is still in the trace.
- **The one overlap the compiler can see is an error.** An arm after a `_` without a guard can never fit, and the checker rejects it.

A match has the cost `else` has.
An arm's meaning depends on the arms above it, the `_` arm is an `else` in everything but name, and moving an arm can change a decision.
The trace also stops at the arm that applied: it doesn't say which later arms would have fit.
Sigil accepts that for a list of cases over one value, because the list written as negations is harder to get right than the list written in order.
For two cases, `when x` and `when not x` are still the clearer form.

The rules are under [`match`](/reference/policy-files/#match), and how it's evaluated under [Match](/reference/evaluation/#match).

## What the trace buys you

Because every block runs, the evaluator can report every candidate, not just the winner. The trace lists each candidate with its policy, reason and source position (the whole call chain, for a rule reached through invocations), and for every candidate of the winning decision it records which conditions held. If two branches produce the same decision and reason, both show up with their own conditions. When someone asks "why was this denied and not approved", the answer is in the trace: the approve fired too, and deny outranked it.

A first-match engine can't give you that. It stopped looking after the first match.

## Ties within one decision

Precedence settles conflicts between different decisions. It doesn't settle ties within one decision: if two `approve` rules fire with different bake times, something has to happen, and picking the earlier one in the file would be the order dependence this page exists to rule out.

Sigil answers with the kind, not with a position. Reasons are declared on each decision and can be ranked there, so `approve(reason: release_manager)` and `approve(reason: payments_sre)` compete the same way `deny` and `approve` do, by a line in the kind. No step of the [resolution rule](/reference/evaluation/#resolution) reads a position.

Take the canonical example, a critical service deployed by someone who is a release manager and also on `payments-sre`. `deploy.production`'s `approve(reason: release_manager)` (bake 1h, the kind's default) and the team's `approve(reason: payments_sre, bake: 15m)` both fire. With `precedence approve: release_manager > payments_sre` in the kind, the release manager's approval wins, wherever the two rules sit. Without that line, the `collect one` deploy kind can't pick, so `Eval` returns a `*ConflictError` naming both candidates, together with the kind's default. A kind that wants the host to see both approvals declares `collect all` instead, and the host takes the shorter bake in a few lines of Go over `Approve.MatchAll`. Either way, moving the team rule above the call changes nothing.

## What you give up

Order independence isn't free. You can't write "try the specific rule, fall back to the general one" as two rules in sequence; you have to make the general rule's condition exclude the specific case, or rely on the fact that the specific rule's decision has higher precedence. For authors used to first-match engines that's extra writing. When the cases are all about one value, a [`match`](#why-match-is-ordered) writes them in order inside one block; across rules, policies and files there's no such form, on purpose. What it buys is that nobody has to debug why moving a rule changed a result, because moving a rule can't.

## Related

- [Decisions and reasons](/understanding/decisions/) covers candidates, folding equal candidates and conflicts.
- [Kinds as contracts](/understanding/kinds/#why-collect-is-always-spelled-out) covers why `collect one` needs `precedence`.
