---
title: Policy files
icon: mdi:file-document-outline
createTime: 2026/09/24 22:30:00
permalink: /reference/policy-files/
---

The statements of policy and module documents in `.sigil` files.

A complete team policy is in [Per-team policies](/guides/team-policies/#compose-with-invocations).

## Statements at a glance

| Statement                                                         | Where               | Meaning                                                                                          |
| ----------------------------------------------------------------- | ------------------- | ------------------------------------------------------------------------------------------------ |
| `policy <name>: <Kind>@<N>`                                       | first statement     | Names the policy, the kind it implements and the kind version it was written against             |
| `module <name>[: <Kind>@<N>]`                                     | first statement     | Names a [module](#modules), and its kind and version unless it's a module without a kind        |
| `use <path>`                                                      | after the header    | Imports names from another policy or module. Never adds rules by itself                          |
| `param <name>: <type> [= <expr>] [, min: <expr>] [, max: <expr>]` | top level           | Typed input set at instantiation. No default means required; bounds limit what a caller may bind |
| `[pub] let <name> = <expr>`                                       | top level or nested | Named, reusable expression. `pub` lets other documents import it; only at the top level          |
| `when <expr> { ... }`                                             | top level or nested | Rule block. Body holds nested `when` and `match` blocks, decisions, asserts and invocations      |
| `match <expr> { <pattern> => ... }`                               | top level or nested | Compares one subject with its arms in source order; only the first arm that fits applies         |
| `assert("<reason>", <expr>)`                                      | top level or nested | Condition that must hold, or evaluation fails with an assertion error                            |
| `<policy>(<param>: <expr>, ...)`                                  | top level or nested | Invokes an imported policy, adding its rules with its params bound                               |

After the imports, statements come in any order, and their order never changes a decision. The arms inside one [`match`](#match) are the exception: they're tried in the order they're written. [Modules](#modules) allow only `use` and `let`. A policy or module can't declare an enum or a type; they come from the kind. Kind files use a different set of statements; see [Kind files](/reference/kind-files/).

## `policy`

```sigil
policy deploy.production: DeployApproval@1
```

- The header is the first statement of a policy document. Each policy document has exactly one.
- The name is a dotted [policy name](/reference/lexical/#policy-names).
- The part after the colon names the kind the policy is checked against. Every input, host function, type and decision the policy can refer to comes from that kind.
- Referring to a kind the host doesn't know is a compile error.
- `@1` pins the kind version the policy was written against. The pin is required; a missing pin is an error that suggests the kind's current version. Which pins the host accepts: [Versioning](/reference/kind-files/#versioning). How a name the kind added later is treated: [Identifiers](#identifiers).

Why: [Kinds as contracts](/understanding/kinds/).

## `use`

```sigil
use deploy.production                         // binds `production`
use deploy.production as approvals            // binds `approvals`
use deploy.common                             // qualified: common.cleared
use deploy.common.{cleared, owns_service}     // selective
use deploy.common.{owns_service as owner}     // selective with alias
```

`use` brings names from another document into scope. It never adds rules by itself: an imported policy contributes nothing until it's [invoked](#policy-invocation).

| Form                  | Binds                                                       |
| --------------------- | ----------------------------------------------------------- |
| `use a.b` of a module | Qualifier `b`: `b.cleared` reads the module's `cleared`     |
| `use a.b` of a policy | Name `b`, to invoke and to read its `pub let`s as `b.<let>` |
| `use a.b as c`        | The same, under the name `c`                                |
| `use a.b.{x, y}`      | Each listed `pub let` under its own name                    |
| `use a.b.{x as z}`    | The listed `pub let` under the name after `as`              |

- The last path segment is the bound name unless `as` renames it.
- A path names a document in the bundle: `use deploy.common` finds the document whose header is `module deploy.common`, in whichever file it lives. See [Name resolution](/reference/bundles/#name-resolution).
- The imported document must be written against the same kind, or be a [module without a kind](#modules-without-a-kind). Importing a module or policy written against another kind, or a kind document, is a compile error.
- Imports come right after the header, before any `param`, `let`, rule or invocation.
- An imported name that collides with an input, host function, param, `let` or another import is a compile error. Nothing shadows silently.
- There are no wildcard imports. Every name used in a document is either defined there or listed in a `use`.
- The import graph must be acyclic.
- An unused import is the [`unused-import`](/reference/lints/) lint warning, not an error.

```text
payments/production.sigil:3:31: error: `release` is already the name of an input
  |
3 | use deploy.common.{cleared as release}
  |                               ^^^^^^^
  = help: every name in a document means one thing; rename one of them
```

### Importing from a policy

- A policy's `pub let`s are imported the same way as a module's: selectively, `use deploy.guardrails.{is_hotfix}`, or through a whole import, `guardrails.is_hotfix`.
- A whole import of a policy also binds the name you invoke it by, so one `use` serves both.
- A `pub let` in a policy can't depend on a param, directly or through other `let`s. The compiler reports it where the `let` is declared, not where someone imports it.

```text
deploy/guardrails.sigil:5:9: error: let `soak_ok` can't be `pub`: it reads param `min_soak`
  |
5 | pub let soak_ok = release.soak >= min_soak or release.hotfix
  |         ^^^^^^^
  = help: a param has no value outside an invocation; move the let to a module, or drop `pub`
```

## `param`

```sigil
param approvers: list<string>
param tiers: list<Tier> = [standard, internal]
```

A param is a typed value supplied when the policy gets instantiated. It has a name, a type and optionally a default.

- A param without a default is required. Instantiating the policy without binding it is a compile error.
- A default must have the declared type and must be a constant expression: literals, list and map literals of literals, and arithmetic on those. It can't read inputs, lets or other params.
- The type can be any type from [Types](/reference/types/) except optional types.
- A default of an enum type is a bare value, a list of them such as `[standard, internal]`, or a map keyed by them.

| Bound by                                                                                                                       | Checked                          |
| ------------------------------------------------------------------------------------------------------------------------------ | -------------------------------- |
| A policy that [invokes](#policy-invocation) this one                                                                           | At compile time, at the argument |
| The Go host, through `policy.Params` when it compiles or loads the policy; see [Load options](/reference/go-api/#load-options) | By `Load` or `Compile`           |

### Bounds

```sigil
param min_soak: duration = 24h, min: 1h, max: 48h
```

`min` and `max` limit the values a caller may bind: `guardrails(min_soak: 0s)` is a compile error.

- Bounds apply to `int`, `float` and `duration` params.
- Each is optional, both are inclusive, and they may come in either order.
- A bound is a constant of the param's type, like a default.
- `min` can't be above `max`, and the default must lie between them.
- An invocation argument is checked against the bounds when the policy compiles, at the argument that breaks it.
- A value bound from Go through `policy.Params` is checked by `Load` or `Compile`.
- Nothing is left to evaluation time, so a bad value never fails an evaluation.
- `min` and `max` are names in a named-argument position, not keywords, so a kind can still declare `fn max(int, int) -> int`.

```text
teams/payments.sigil:5:22 (payments.production): error: min_soak: 0s is below the minimum 1h
  |
5 | guardrails(min_soak: 0s)
  |                      ^^
  = help: deploy.guardrails declares `param min_soak: duration = 24h, min: 1h, max: 48h`
```

For a required guardrail, [`policy.From`](/reference/bundles/#trusted-sources) loads the file that declares its bounds from a trusted source. Why: [Composition without templating](/understanding/composition/).

## `let`

```sigil
let owns_service = actor.teams any in service.owners
let cleared = split(service.labels["regions"], ",") all in actor.regions
```

A `let` binds a name to an expression.

- The compiler infers the type from the expression. There's no annotation.
- The expression can use inputs, params, host functions, other lets and imported lets (`cleared`, or `common.cleared` through a whole-module import).
- A top-level `let` is visible in the whole document. A `let` inside a `when` body or the braced body of a `match` arm is visible in that body and the blocks nested in it, and nowhere else, not even in the `when`'s own condition or the arm's own pattern and guard. See [Scoped lets](#scoped-lets).
- A `let` is private to its document unless it's declared `pub let`. Only a `pub let` can be imported. See [Exporting lets](#exporting-lets).
- Lets must form a directed acyclic graph. `let a = b` together with `let b = a` is a compile error, and so is any longer cycle.
- A let is a name for an expression, not a mutable variable. It can't be reassigned, and binding the same name twice is a compile error.
- The order of `let` statements doesn't matter; a let may refer to one declared further down. The same holds inside a `when` body and an arm's body.

```text
deploy/fresh.sigil:4:37: error: let `fresh` depends on itself
  |
4 | let settled = release.hotfix or not fresh
  |                                     ^^^^^
  = help: lets form a directed acyclic graph; a let can't depend on itself, even through other lets
```

### Scoped lets

```sigil
when active {
  let sre = any r in actor.roles: r like "sre-*"
  when sre and release.hotfix { approve(reason: release_manager) }
  when sre and not release.hotfix { review(reason: service_owner, approvers: approvers) }
}
```

A `let` inside a body names a sub-expression that several nested blocks share, without making it visible to the rest of the document.

- It can read everything its body can: inputs, params, top-level lets, imports, and the lets of every enclosing body.
- It can't shadow anything. Its name can't be taken by an input, host function, decision, param, import or any other `let` in the document, including a `let` in an unrelated `when` body or `match` arm.
- It can't be `pub`.
- It's only evaluated when its body is reached, so it can rely on the enclosing conditions: in `when len(xs) > 0 { let first = xs[0] ... }`, with `len` a host function the kind declares, the index can't fail. See [Evaluation semantics](/reference/evaluation/#lets).

### Exporting lets

```sigil
module deploy.common: DeployApproval@1

pub let cleared = split(service.labels["regions"], ",") all in actor.regions and not restricted
let restricted = service.labels has "restricted"
```

- `pub let` makes a top-level `let` importable.
- A `let` without `pub` is private: other lets and rules in the same document can use it, and a `use` that names it is a compile error.
- The rule is the same for modules and policies.
- A private `let` that nothing reads is the [`unused-let`](/reference/lints/) lint warning.

## `when`

```sigil
when cleared {
  when service.tier == critical
    and "release_manager" in actor.roles {
    approve(reason: release_manager)
  }

  when service.tier in tiers
    and owns_service {
    review(reason: service_owner, approvers: approvers)
  }
}
```

A `when` block has a condition and a body in braces.

- The condition must have type `bool`. Anything else is a compile error; there's no truthiness.
- The body contains nested `when` and [`match`](#match) blocks, [scoped lets](#scoped-lets), [decision constructors](/reference/decisions/), [asserts](#assert) and [policy invocations](#policy-invocation), and nothing else. There's no `param`, no `use` and no bare expression inside a body.
- There's no `else`. Write `when not x { ... }` instead, or a [`match`](#match) when the first of several cases that fits should be the only one that applies.
- A nested `when` fires only if every enclosing condition holds: nesting is a conjunction. See [Evaluation semantics](/reference/evaluation/).
- A body may contain more than one decision constructor. Each one that's reached becomes its own candidate.

## `match`

```sigil
match service.tier {
  critical if "release_manager" in actor.roles => approve(reason: release_manager)
  critical => review(reason: service_owner, approvers: ["release-managers"])
  in tiers => {
    let owners = filter o in service.owners: o != actor.name
    review(reason: service_owner, approvers: owners)
  }
  _ => deny(reason: not_eligible)
}
```

A `match` compares one subject with the patterns of its arms, in the order they're written, and only the first arm that fits applies.

- The subject is one expression of any type. It ends at the `{`, as a `when` condition does.
- An arm fits when its pattern fits the subject and its guard, if it has one, holds.
- The arms are tried from the first to the last. The body of the first arm that fits applies, and no later arm is tried, even one that would fit too.
- When no arm fits, the match does nothing. That isn't an error; write a `_` arm to cover every other subject.
- A match needs at least one arm.
- A match is a statement at the top level, inside a `when` body and inside the braced body of another arm. Like a nested `when`, it only applies while every enclosing condition holds.
- A module can't contain a match.

For a critical service, the first arm above applies for a release manager and the second for everyone else. A `standard` service falls through to `in tiers`, with `tiers` the param from [`param`](#param).

### Arm order

A match is the one place in Sigil where source order decides: swapping two arms can change which one applies.

- The order only matters inside one match. Two `match` blocks, a `match` and a `when`, the statements around them and the files of a bundle still don't depend on their order.
- A match doesn't end the evaluation. The decision its arm constructs is a candidate like any other, and the kind's `precedence` ranks it against the candidates of every other rule.
- An arm after a `_` without a guard can never fit, which is a compile error. No other overlap is checked: two arms with the same pattern compile, and the second never applies.
- Nothing checks that the arms cover every subject, not even for an enum.

```text
deploy/production.sigil:5:3: error: this arm can never fit
  |
5 |   "staging" => approve(reason: release_manager)
  |   ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
  = help: the arm `_` on line 4 fits every subject; move this arm above it or remove it
```

Why a policy language without rule order has this: [Why `match` is ordered](/understanding/order-independence/#why-match-is-ordered).

### Patterns

| Pattern                 | Fits when                                           | Examples                                               |
| ----------------------- | --------------------------------------------------- | ------------------------------------------------------ |
| `_`                     | Always                                              | `_`                                                    |
| A value                 | The subject equals it, as with `==`                 | `critical`, `"payments-api"`, `min_soak + 1h`          |
| An operator and a value | The operator holds for the subject and the value     | `like "payments-*"`, `in tiers`, `< 24h`, `has "team"` |

```sigil
match release.soak {
  < 1h => deny(reason: soak_too_short)
  < 24h if not release.hotfix => review(reason: service_owner, approvers: service.owners)
  _ => approve(reason: release_manager)
}

match service.name {
  like "payments-*" => approve(reason: payments_sre, bake: 15m)
  matches `^internal-[a-z]+$` => approve(reason: release_manager)
  not in ["legacy-billing", "legacy-ledger"] => review(reason: service_owner, approvers: service.owners)
}
```

- The operator is any one comparison, membership or matching operator: `==`, `!=`, `<`, `<=`, `>`, `>=`, `in`, `not in`, `all in`, `any in`, `one in`, `exclusive in`, `has`, `like` or `matches`. The subject is always its left operand.
- A pattern is checked as the comparison it stands for, so every rule on [Expressions](/reference/expressions/) applies: `< 24h` needs a `duration` subject, the value after `like` or `matches` is a string literal, and a bare enum value takes its enum from the subject.
- A pattern without an operator needs a subject that `==` applies to. A list, map or struct subject takes patterns with an operator, such as `has "team"` or `any in admins`, and `_`.
- A pattern's value is one operand at the level of `??`: a literal, a name, a field, a call, arithmetic. It can read inputs, params and lets; it doesn't have to be a constant.
- A pattern is never a condition. `"staging" or "dev" => ...` is a parse error; write `in ["staging", "dev"]`, or put the further condition in a guard.
- `_` is the wildcard only when it's the whole pattern. Everywhere else `_` is an ordinary identifier, so `== _` compares the subject with a `let` named `_`.

```text
deploy/production.sigil:4:13: error: a pattern can't continue with `or`
  |
4 |   "staging" or "dev" => approve(reason: release_manager)
  |             ^^
  = help: a pattern is one value, or one operator and its operand; put a further condition after `if`, like `"prod" if actor.on_call => ...`
```

### Guards

`pattern if condition` narrows an arm: the arm fits only when the pattern fits and the condition holds.

- The condition has type `bool` and reads what a `when` condition reads.
- It's only evaluated when the pattern fits.
- When the guard is false, the arm doesn't fit, and the next arm is tried.
- `_ if condition` fits on the condition alone, whatever the subject.

### Arm bodies

After `=>` comes one decision constructor, one policy invocation, one `assert`, or a body in braces.

- A braced body holds what a `when` body holds: nested `when` and `match` blocks, [scoped lets](#scoped-lets), decision constructors, asserts and invocations.
- Without braces, the body is exactly one constructor, invocation or assert. A `when`, a `match` or a `let` after `=>` needs the braces.
- A `let` in a braced body is a scoped let of that arm. It isn't visible in the arm's pattern or guard, or in any other arm.
- An empty body, `{}`, is allowed. Its arm does nothing and still keeps the later arms from being tried.
- Nothing separates the arms. An arm ends where its body ends, and `sigil fmt` writes one arm per line.
- An invocation in an arm is conditional, like one inside `when`: it doesn't satisfy a [required policy](/reference/evaluation/#required-policies), and the [`gated-assert`](/reference/lints/#gated-assert) and [`gated-deny`](/reference/lints/#gated-deny) lints report it.

[`sigil explain`](/reference/cli/#sigil-explain) and the trace show an arm as a condition that names the subject and the arm, `match service.tier { in [standard, internal] }`. The line means that this arm applied, which includes that no arm above it fit.

How a match is evaluated, and what a runtime error in a pattern does: [Match](/reference/evaluation/#match).

## `assert`

```sigil
assert("negative_soak", release.soak >= 0s)

when service.tier == critical {
  assert("critical_needs_team_label", service.labels has "team")
}

assert("sod_customer_dev", [customer_data_writer, development_environment_writer] exclusive in outcome)
```

An assert states something that must be true whenever it's reached. If its condition is false, evaluation fails: `Eval` returns an assertion error, and the host records it as an error, not as a decision.

- The condition must have type `bool`. It can read inputs, params, lets and imported lets, and, unlike any other expression, [`outcome`](/reference/expressions/#decision-values-and-outcome), the decisions evaluation produced, with their payloads through [`outcome.<decision>`](/reference/expressions/#candidates).
- The reason comes first, as in a [decision constructor](/reference/decisions/). It's a string literal, not a name the kind declares. Dynamic text isn't allowed.
- `assert(cond, "reason")` is a parse error that says so.
- An assert may appear at the top level, inside a `when` body or in a `match` arm. Inside a body it's only checked when every enclosing condition holds, and in an arm only when that arm applies. An assert in an invoked policy gets the invocation's enclosing conditions too.
- An assert never produces a candidate and never changes the outcome. It can only fail the evaluation.

An assert that reads `outcome` is checked after the rules, every other assert before them; see [Assertions](/reference/evaluation/#assertions). `exclusive in` over `outcome` keeps two decisions of a [collecting kind](/reference/kind-files/#collecting-kinds) from being granted together. The two phases, and what the host gets back when one fails, are on [Evaluation semantics](/reference/evaluation/#assertions).

Why: [Asserts and decisions](/understanding/asserts/). Open design questions: [Assertions](/project/open-questions/#assertions).

## Policy invocation

```sigil
use deploy.guardrails
use deploy.production

guardrails(min_soak: 4h)

when service.labels["compliance"] == "pci" {
  production(approvers: ["payments-leads", "security-leads"])
}
```

An imported policy is invoked like a decision constructor. A decision constructor produces one candidate; an invocation produces the invoked policy's whole candidate set, with its params bound to the arguments. Both can go at the top level, inside a `when` body or in a `match` arm.

- An invocation inside `when` blocks or `match` arms adds the enclosing conditions to every rule of the invoked policy. The `production(...)` call above behaves exactly as if `deploy.production`'s rules were pasted inside the block. See [Evaluation semantics](/reference/evaluation/#invocation).
- Arguments are named-only, like decision payloads, and a trailing comma is allowed. An enum value takes its type from the param: `production(tiers: [standard])`.
- Every param without a default must be bound, and each value must have the param's type. An unknown name, a type mismatch, or a required param left unbound is a compile error.
- Params with defaults can be left out. The parentheses are still required: `baseline()` invokes a policy (hypothetical here) whose params all have defaults.
- Arguments may reference constants and the invoking policy's own params, but not inputs or `let`s, not even a `let` that only holds a constant. A team can pass its own params through: `production(approvers: approvers)`.
- Only an imported policy of the same kind can be invoked. Invoking a module is a compile error.
- A policy can be invoked more than once with different arguments. Each call is a separate instantiation with its own params.
- Invoking a policy twice with identical arguments is legal; the [`duplicate-invocation`](/reference/lints/) lint warns about it.
- The invocation graph must be acyclic. A policy that invokes itself, directly or through others, is a compile error.
- A host can require that certain policies are invoked unconditionally, so a `when` or a `match` arm can't switch their denies off. See [Required policies](/reference/evaluation/#required-policies).

Why: [Composition without templating](/understanding/composition/).

## Modules

```sigil
module deploy.common: DeployApproval@1

pub let owns_service = actor.teams any in service.owners
pub let cleared = split(service.labels["regions"], ",") all in actor.regions
pub let eligible = "deployer" in actor.roles
  and environment == "production"
  and service.labels has {
    "app.kubernetes.io/managed-by": "argocd",
    "platform.example.com/lifecycle": "ga",
  }
```

A module is a document of shared, typed matchers. It has no rules and no params, so importing from it can never change a decision by itself.

- The header names the kind and pins a kind version the same way a policy's does. The `let`s read inputs and type-check against them. A header with no kind makes a [module without a kind](#modules-without-a-kind).
- A module may contain `use` and `let` statements only. `param`, `when`, `match`, `assert`, decision constructors and invocations are compile errors.
- A module may `use` other modules.
- Only `pub let`s are exported. A module's other lets are private helpers for its own `pub let`s.
- A host can't load or evaluate a module. `Load` on a module's name fails with `deploy.common is a module, not a policy`.

```text
deploy/common.sigil:3:1: error: a module can't contain `param`
  |
3 | param min_soak: duration = 24h
  | ^^^^^^^^^^^^^^^^^^^^^^^^^^^^^^
  = help: a module holds only imports and lets; rules, params and invocations belong in a policy
```

### Modules without a kind

```sigil
module gateway.names

pub let platform_team = "platform"
pub let min_soak = 24h
```

A module whose header names no kind holds constants that documents of every kind import. A host with several kinds keeps the names they share, such as a team's name or a limit, in one place.

- The header is `module` and the name, with no `:`, kind or pin.
- Its `let`s are built from literals, its own `let`s and the `let`s of other modules without a kind. It has no inputs, enum values, types or host functions, since those come from a kind.
- It may `use` only modules without a kind. Policies and modules of every kind may `use` it, the same way they import any module.
- A kind's own types still apply at the importing side: `release.soak < min_soak` type-checks in a policy because `min_soak` is a `duration`.
- It's checked once, whichever kinds import it, and it's part of every kind's bundle. An error in it fails the loads that reach it; see [What a load checks](/reference/bundles/#what-a-load-checks).

```text
shared/limits.sigil:5:20: error: unknown name `soak`
  |
5 | pub let min_soak = soak
  |                    ^^^^
  = help: a module without a kind holds constants: literals, its own lets and the lets of other modules without a kind; inputs, enum values and host functions come from a kind, so name it in the header, `module <name>: Kind@N`
```

A document that imports across kinds gets an error that points at the fix:

```text
deploy/gate.sigil:3:5: error: `access.words` is written against another kind, Grant
  |
3 | use access.words
  |     ^^^^^^^^^^^^
  = help: a document imports documents of its own kind and modules without a kind; move what both kinds share to a module without a kind, `module <name>`
```

## Identifiers

Each policy and module has one flat top-level namespace containing:

- the kind's inputs, host functions and decisions, its enums' names and every value of its enums,
- the document's own params and lets, including the lets inside `when` bodies and `match` arms,
- every name bound by a `use`.

| Case                                                                                                                   | Result                                                                                                                                                                    |
| ---------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Two of these names collide                                                                                             | Compile error. Nothing shadows anything                                                                                                                                   |
| A `param` named `release` in a kind that declares `input release`                                                      | Compile error                                                                                                                                                             |
| A quantifier, filter or collect variable named `approvers` in a policy with a param of that name                       | Compile error                                                                                                                                                             |
| A `let` called `deny` in a kind that declares `decision deny`                                                          | Compile error. Decision names are in the namespace, because a bare decision name is a [value](/reference/types/#decision) in `assert` conditions                          |
| A `let`, param or quantifier variable named `critical` in a kind whose `enum Tier` declares `critical`                 | Compile error                                                                                                                                                             |
| A `let`, param or quantifier variable named `Tier` in a kind that declares `enum Tier`                                 | Compile error                                                                                                                                                             |
| An import whose bound name is a decision                                                                               | Compile error; rename it with `as`                                                                                                                                        |
| A reason with the same name as anything else                                                                           | Allowed. Reasons aren't in the namespace: `let release_manager = ...` is fine next to `approve(reason: release_manager)`, and so is an enum value named `release_manager` |
| A document pinned below the kind's current version collides with an input, host function, decision, enum or enum value | Allowed. The document's own name wins, the kind's name is out of reach in that document, and the [`shadowed-kind-name`](/reference/lints/) lint says so                   |
| The same collision in a document pinned to the current version                                                         | Compile error                                                                                                                                                             |
| Two of the document's own names collide, at any pin                                                                    | Compile error                                                                                                                                                             |

Reasons only appear after a decision's name, as `approve.release_manager`, or after `reason:` in a constructor. Two enums may share a value name; which one a bare name means is on [Enum values](/reference/expressions/#enum-values).

Why: [Why the language looks like this](/understanding/language-choices/) and [Adding a name never breaks a policy](/understanding/kinds/#adding-a-name-never-breaks-a-policy).
