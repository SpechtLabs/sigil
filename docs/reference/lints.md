---
title: Lints
icon: mdi:clipboard-check-outline
createTime: 2026/09/29 12:00:00
permalink: /reference/lints/
---

The lints [`sigil check`](/reference/cli/#sigil-check) reports, their default levels, and how [the configuration file](/reference/config/) sets them.

## Lints

| Lint | Default |
| --- | --- |
| [`unused-import`](#unused-import) | warn |
| [`shadowed-kind-name`](#shadowed-kind-name) | warn |
| [`unused-let`](#unused-let) | warn |
| [`gated-assert`](#gated-assert) | warn |
| [`gated-deny`](#gated-deny) | warn |
| [`duplicate-invocation`](#duplicate-invocation) | warn |
| [`similar-reason`](#similar-reason) | warn |
| [`shared-reason`](#shared-reason) | warn |
| [`qualified-imports`](#qualified-imports) | off |
| [`path-matches-name`](#path-matches-name) | off |

- A lint at `warn` is reported as a warning, which doesn't fail the check. At `error` it's reported as an error, which does. At `off` it isn't reported.
- A finding names its lint in brackets at the end of the message line.
- Lints only run on a bundle that type-checks, since they read what the checker learned about each document.

```text
payments/production.sigil:11:3: warning: deploy.guardrails holds deny rules and is invoked under `when` [gated-deny]
   |
11 |   guardrails()
   |   ^^^^^^^^^^^^
   = help: its deny rules only fire while the condition holds; invoke it at the top level, or have the host require it
```

### `unused-import`

Default `warn`. Fires when a `use` binds a name nothing references. Invoking an imported policy counts as a reference.

### `shadowed-kind-name`

Default `warn`. Fires when a document pinned to an older kind version keeps a name the kind has since given to an input, host function, decision, [enum](/reference/kind-files/#enum) or enum value. Rename it and raise the pin; see [Adding a name never breaks a policy](/understanding/kinds/#adding-a-name-never-breaks-a-policy).

A document pinned to `DeployApproval@1` keeps its `let batch` after version 2 adds `batch` to `enum Tier`:

```text
deploy/production.sigil:6:5: warning: batch shadows the kind's Tier value batch, added after the version this document pins [shadowed-kind-name]
  |
6 | let batch = service.labels["schedule"] == "nightly"
  |     ^^^^^
  = help: the kind's Tier value is out of reach here; rename batch and raise the document's pin to DeployApproval@2
```

### `unused-let`

Default `warn`. Fires when a `let` that isn't `pub` is never read. Only private lets are checked, since a `pub let` may have importers in other files.

### `gated-assert`

Default `warn`. Fires when a policy that contains asserts, directly or through the policies it invokes, is invoked inside `when` or in a `match` arm and isn't required, by `require:` in [the configuration file](/reference/config/) or by `--require`. Its asserts only run while the gate holds.

### `gated-deny`

Default `warn`. Fires when a policy that contains denies, directly or through the policies it invokes, is invoked inside `when` or in a `match` arm and isn't required, by `require:` in [the configuration file](/reference/config/) or by `--require`. Its denies only fire while the gate holds. A deny is a constructor of the decision a `collect one` kind ranks highest; a `collect all` kind has none.

### `duplicate-invocation`

Default `warn`. Fires when a document invokes the same policy twice with identical arguments, in any order. The same invocation in two arms of one `match` isn't reported, since only one arm applies.

### `similar-reason`

Default `warn`. Fires when a reason a document declares on a decision with an [open reason list](/reference/kind-files/#open-reason-lists) is one edit away from another reason of that decision: one the kind declares, or one the document gave the decision earlier. On an open decision the checker takes every name, so a misspelled reason compiles as a reason of its own. It then ranks below the reasons the kind declares, and the host counts it apart from the reason the author meant.

- One edit is a letter added, dropped or replaced, two adjacent letters swapped, or a difference in case alone.
- A constructor's `reason:` is checked, and so are the reasons an expression names: `route.fill_bedrok_quota` and `outcome.route.fill_bedrok_quota`.
- Each name is reported once, where the document first uses it.
- Names that number or letter a series aren't reported: `tier1` and `tier2`, `zone_a` and `zone_b`. Neither are names shorter than four characters.
- A closed decision never triggers it. There a misspelled reason is a compile error.
- Two reasons that really are that close get clearer names, or the lint is set to `off`.

```text
gateway/routes.sigil:20:17: warning: reason fill_bedrok_quota is one edit away from fill_bedrock_quota, a reason of route on line 8 [similar-reason]
   |
20 |   route(reason: fill_bedrok_quota, target: "bedrock")
   |                 ^^^^^^^^^^^^^^^^^
   = help: did you mean `fill_bedrock_quota`? route takes any reason, so a misspelled one compiles as a reason of its own
```

### `shared-reason`

Default `warn`. Fires when a policy constructs a decision with an [open reason list](/reference/kind-files/#open-reason-lists) three times or more and every constructor gives the same reason. The kind opened the list so that each rule can say why it exists. One reason on every rule, such as `matched`, tells the host, the trace and a metric which decision won and nothing about which rule decided.

- The count is per decision and per document: the constructors a policy or module writes itself, at any depth of `when`. The constructors of a policy it invokes count for that policy.
- Two constructors with one reason aren't reported. Two branches often mean the same thing.
- A reason the kind declares counts like one the policy declares: three `route(reason: pinned)` and nothing else are reported.
- One constructor with a different reason is enough to keep the lint quiet. It doesn't judge whether the rest share a reason for good cause.
- A closed decision never triggers it. Its reasons are the kind's choice, and the kind may declare only one.
- The finding is on the first constructor's reason.
- When the rules really do share one reason, set the lint to `off`, or ask whether the decision needs an open list.

```text
gateway/routes.sigil:6:17: warning: all 3 route constructors in gateway.routes give the reason matched [shared-reason]
  |
6 |   route(reason: matched, target: "bedrock")
  |                 ^^^^^^^
  = help: route takes any reason, so give each rule its own, one that says why the rule exists; the result then tells the rules apart
```

### `qualified-imports`

Default `off`. Fires when a selective import is used. It's for teams that want Go-style provenance at every use site.

### `path-matches-name`

Default `off`. Fires when a file holds a document whose name doesn't match the file's path; see [File names](/reference/bundles/#file-names). Repositories that protect required policies with CODEOWNERS should promote it to `error`. Why it isn't a security control: [Bundles and trust](/understanding/bundles/).

## Setting levels

The `lints` key of [the configuration file](/reference/config/) sets each lint to `off`, `warn` or `error`. Lints it doesn't name keep their defaults, and an unknown lint or level is an error.

```yaml
# sigil.yaml
lints:
  gated-deny: error
  path-matches-name: error
  qualified-imports: warn
```
