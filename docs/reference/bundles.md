---
title: Bundles
icon: mdi:package-variant-closed
createTime: 2026/09/29 12:00:00
permalink: /reference/bundles/
---

How the documents in `.sigil` files form a bundle, how names resolve in it, how one bundle serves several kinds, and where required policies come from.

Why: [Bundles and trust](/understanding/bundles/).

## Documents

```sigil
module deploy.common: DeployApproval@1

pub let cleared = split(service.labels["regions"], ",") all in actor.regions

---

policy deploy.guardrails: DeployApproval@1

param min_soak: duration = 24h

when release.soak < min_soak and not release.hotfix {
  deny(reason: soak_too_short)
}
```

- A file holds one or more documents. A document is a policy, a module or a kind.
- A policy names the kind it's written against in its header. A module names one too, or leaves it out: `module gateway.names` is a [module without a kind](/reference/policy-files/#modules-without-a-kind), which documents of every kind import.
- A document starts with its header, `policy`, `module` or `kind`, and ends where the next header starts or at the end of the file.
- A header keyword can't start a statement inside a document, so a header at the top level always starts a new document.
- Inside braces, after `.` or as a named argument, `policy`, `module` and `kind` are ordinary names: a `type Resource { kind: string }` body or a `resource.kind` read never ends a document. See [Source files](/reference/grammar/#source-files).
- The `---` separator is optional. `sigil fmt` always writes it between documents. See [Document separators](/reference/lexical/#document-separators) for how it lexes.
- A `---` before the first document or after the last one is allowed, and so are several in a row. `sigil fmt` removes the extras.
- A comment directly above a header belongs to the document that follows it: `sigil fmt` writes the `---` above the comment, not between the comment and the header.
- A file with no documents at all is valid and contributes nothing.

## Bundles

A bundle is every document in every file the host or the CLI loads, indexed by the name in each header.

| Rule                                             | Consequence                                                                                                                                                                        |
| ------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Each name has one definition                     | A name defined twice in a bundle is a compile error that points at both definitions                                                                                                |
| The host names the root policy                   | One bundle can hold many policies; the host picks the entry point                                                                                                                  |
| A module can't be a root                         | It has no rules to evaluate. `Load` on a module's name fails with `deploy.common is a module, not a policy`                                                                        |
| A bundle holds the documents of many kinds       | Each kind compiles its own policies from the same bundle; see [One bundle, many kinds](#one-bundle-many-kinds)                                                                     |
| A load checks what its roots reach               | An error in a document the root never uses doesn't fail the load; see [What a load checks](#what-a-load-checks)                                                                     |
| `Compile` takes a one-file bundle                | The source string may hold several documents, imports resolve among them, and the root and what it uses are checked; see [Loading](/reference/go-api/#loading)                     |
| The CLI builds one bundle from all its arguments | A name defined in two files is an error there too; see [Inputs](/reference/cli/#inputs)                                                                                            |

```text
policies.sigil:42:8: error: policy payments.access is defined twice
   |
42 | policy payments.access: DeployApproval@1
   |        ^^^^^^^^^^^^^^^
   = help: first defined at teams/payments.sigil:1:1; documents resolve by name, so each name has one definition
```

On a hot reload, the host keeps the last policy that loaded; see [Reload without an outage](/guides/configmaps/#reload-without-an-outage). To catch a broken document before a bundle ships, see [Check policies in CI](/guides/ci/).

## Name resolution

- `use deploy.common` resolves to the document named `deploy.common`, wherever it is. A name is never a file path.
- Files are plain containers. One key per team, one file per policy, or everything in one file all resolve the same way.
- The imported document must be written against the same kind as the importing one, or be a [module without a kind](/reference/policy-files/#modules-without-a-kind); see [`use`](/reference/policy-files/#use).
- A `use` of a kind's name is a compile error.
- With a [trusted source](#trusted-sources), its documents resolve first: a required policy and everything it uses, and the modules a team imports from it, come from that source, not from the bundle.

## One bundle, many kinds

A host with several kinds keeps their policies in one bundle. It reads the bundle once with [`policy.ReadBundle`](/reference/go-api/#readbundle) and loads from it with each kind:

```go
b, err := policy.ReadBundle(os.DirFS("/etc/policies"))
if err != nil {
	return err // a file couldn't be read
}
access, accessErr := Access.LoadRoots(b)
deploy, deployErr := Deploy.LoadRoots(b)
```

- `ReadBundle` reads and parses every `.sigil` file once. Each `Load` and `LoadRoots` reuses the parsed documents, so a second kind costs its own check and compile, not a second read.
- A kind compiles the policies written against it. A policy or module written against another kind isn't an error. Its name still counts: each name has one definition across every kind.
- A document imports documents of its own kind and [modules without a kind](/reference/policy-files/#modules-without-a-kind). A `use` of a document of another kind is a compile error, `` `access.words` is written against another kind, Grant ``.
- `Load` with the name of a policy of another kind fails with `policy access.oncall is written against kind AccessGrant, not DeployApproval`.
- Each load returns its own error, so [a kind fails alone](#what-a-load-checks): `accessErr` says nothing about `deploy`.
- [`CheckKinds`](/reference/go-api/#checkkinds) reports the policies and modules written against a kind the host doesn't load, which catches a typo in a header that would otherwise leave a policy out without a word.

A plain `fs.FS` passed to `Load` works as before, and holds documents of other kinds the same way. `ReadBundle` saves the repeated read and gives every kind the same snapshot of the files.

## Roots

A root is a policy of a kind that no other policy of that kind invokes. [`Kind.LoadRoots`](/reference/go-api/#loadroots) compiles all of them together, as if one root policy invoked each of them at the top level with no arguments:

```sigil
policy deploy.guardrails: DeployApproval@1
// invoked by nothing: a root

---

policy payments.production: DeployApproval@1

use payments.checks

checks()
// invoked by nothing: a root

---

policy payments.checks: DeployApproval@1
// invoked by payments.production: not a root
```

| Rule                                    | Detail                                                                                                                                                                                                 |
| --------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| An invocation under `when` counts       | A policy invoked anywhere in another policy of the kind isn't a root, even when the call is conditional                                                                                                 |
| A `use` alone doesn't count             | A policy another one imports for its `pub` lets and never invokes is still a root                                                                                                                      |
| Trusted policies aren't roots           | A policy from a [trusted source](#trusted-sources) takes part only when a root invokes it or the host [requires](/reference/evaluation/#required-policies) it                                           |
| Roots are ordered by name               | [`Policy.Roots`](/reference/go-api/#policy) lists them. The order never changes a decision; it orders candidates of equal rank in the result, and failing asserts                                     |
| A root is compiled with no arguments    | A root's param needs a default or a value from [`policy.Params`](/reference/go-api/#load-options), or the load fails with `` param `team` of root payments.production has no value ``                |
| `Params` binds a name in every root     | `policy.Params{"team": "payments"}` binds `team` in each root that declares it. A name no root declares fails with `no root of DeployApproval has a param "team"`                                      |
| The kind needs a policy                 | A bundle with no policy of the kind fails with `bundle has no DeployApproval policy`. A host that allows this checks [`Bundle.Kinds`](/reference/go-api/#readbundle) first                              |
| The union has a name                    | `Policy.Name` returns `roots:DeployApproval`, which isn't a name a document can have                                                                                                                   |

The CLI compiles the same union with `sigil check --roots`, `sigil eval --roots` and a test file's [`roots:`](/reference/test-files/); see [`sigil check`](/reference/cli/#sigil-check).

## What a load checks

A load checks its roots and every document they reach through `use`, and nothing else. A broken document stops only the kinds whose roots reach it.

| Where the error is                                           | `Load` of one root                    | `LoadRoots` of a kind                       |
| ------------------------------------------------------------ | ------------------------------------- | ------------------------------------------- |
| The root, or a document it reaches through `use`             | Fails                                 | Fails                                       |
| Another policy of the same kind                              | Loads                                 | Fails: every policy of the kind is in scope |
| A module no policy of the kind uses                          | Loads                                 | Loads                                       |
| A document of another kind                                   | Loads                                 | Loads                                       |
| A name defined twice, when the load reaches that name        | Fails                                 | Fails                                       |
| A name defined twice that the load doesn't reach             | Loads                                 | Loads                                       |
| A kind document of the host's kind that doesn't match        | Fails                                 | Fails                                       |
| Text outside every document, or a header that doesn't parse  | Fails, for every kind                 | Fails, for every kind                       |

- A header that doesn't parse fails every load of every kind. Without a header the loader can't tell the document's name or kind, so it can't tell which kind the document belongs to, or which name it would have defined twice.
- A header that parses fences its document. A syntax error after it belongs to that document, up to the next `---` line or the next header, and fails only the loads that reach the document.
- A name defined twice fails every load that reaches the name, whichever kinds the two documents are written against, and whether the first definition is in the bundle or a trusted source. A load that doesn't reach the name isn't stopped by it. `LoadRoots` reaches the name of every policy of its kind, so a policy of the kind whose name is taken always fails it.
- The same rules hold for a [trusted source](#trusted-sources): an error in a trusted document fails the loads that reach it.

`sigil check` without `--policy` or `--roots` reports every error in every document, so CI still catches a broken document no root uses. With `--policy` it checks what `Load` checks, and with `--roots` what `LoadRoots` checks, with one difference: text outside every document fails every load in a host, and `sigil check --policy` reports it only when it's in a file the scope reaches.

## Loading files

The host passes the bundle as an `fs.FS`, such as an `embed.FS`, `os.DirFS` or `policy.MapFS`; see [Loading](/reference/go-api/#loading).

| Rule           | Detail                                                                                                                                                         |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Extension      | The loader reads every file whose name ends in `.sigil`, in every directory. ConfigMap keys need the extension too (`policies.sigil`)                          |
| Dot entries    | Every file or directory whose name starts with `.` is skipped, which includes kubelet's `..data` directory and its timestamped siblings in a mounted ConfigMap |
| Symbolic links | Followed. The loader checks each entry with `fs.Stat`, never with the directory entry's type (`DirEntry.Type()`)                                               |
| `policy.MapFS` | Turns a ConfigMap's `data`, a `map[string]string`, into an in-memory `fs.FS` with each key as a file name                                                      |

The CLI takes files, directories and stdin; see [Inputs](/reference/cli/#inputs). To load a ConfigMap, see [Policies in a ConfigMap](/guides/configmaps/).

## Kind documents in a bundle

- Kind documents aren't part of the name index.
- A kind document is never taken as the contract. The kind always comes from the host's Go definition. The CLI, which has no Go definition unless it's a host binary, is the exception; see [Kinds](/reference/cli/#kinds).
- A kind document with the host kind's name must match that contract (`Deploy.Schema()`) exactly, or the load fails. This catches a stale export.
- A kind document for another kind is ignored.

A mismatch fails with `kind document DeployApproval doesn't match the host's kind` and the help `the host's Go definition is the contract; regenerate this file from Schema()`.

## Trusted sources

```go
policy.Require("deploy.guardrails", policy.From(platformFS))
policy.Trusted(vocabularyFS)
```

`policy.From(fsys)`, passed inside [`policy.Require`](/reference/evaluation/#required-policies), names the source a required policy must come from. [`policy.Trusted(fsys)`](/reference/go-api/#trusted) adds a trusted source without requiring any policy from it, such as the vocabulary modules a platform ships. The loader reads every trusted source into one trusted bundle, separate from the one passed to `Load`.

```go
//go:embed platform
var platformFS embed.FS // or a platform-owned ConfigMap, mounted separately

//go:embed vocabulary
var vocabularyFS embed.FS

p, err := Deploy.Load(policy.MapFS(cm.Data), "payments.production",
	policy.Require("deploy.guardrails", policy.From(platformFS)),
	policy.Trusted(vocabularyFS))
```

- A trusted document resolves before the untrusted bundle's. The required policy is taken from the trusted bundle, and so is everything it imports and invokes. A trusted document never resolves a name in the untrusted bundle.
- Every name a trusted source defines is reserved. A document in the untrusted bundle that claims one of them, such as `deploy.guardrails` or `deploy.common`, is a compile error naming both definitions. Neither side overrides the other. A document that's a byte-for-byte copy of the trusted one is the same definition and is left out, so the bundle may hold the trusted source's directory too, as a repository that holds the platform's directory and the teams' does.
- A trusted document is checked when a load reaches it, like any other; see [What a load checks](#what-a-load-checks). `sigil check` without `--policy` checks all of them.
- A nil trusted source, or one that holds no policy or module, fails the load, since it would protect nothing: `the trusted source passed to Trusted holds no policies or modules`.
- Several options may name the same source, `Trusted` and `From` alike, and the loader reads it once. It recognizes the same source by value for a comparable `fs.FS`, such as `embed.FS` or `os.DirFS`, and by map identity for a map-backed one such as `policy.MapFS`. Two values it can't tell are the same, such as two `fs.Sub` calls for one directory, are each read, and the second one's documents are copies.
- Two trusted sources, or a trusted source and the bundle, may each hold a file of the same path, such as two ConfigMaps keyed `policies.sigil`. Every diagnostic quotes the file it's about.
- Team policies import and invoke trusted documents by name as usual: `use deploy.guardrails` and `use deploy.common.{cleared}` work unchanged.
- Without `From`, the required policy is looked up like any other document: in the trusted bundle first, then in the untrusted one.
- A required policy bounds its own params with [`min` and `max`](/reference/policy-files/#bounds). `Require` takes no bounds of its own.
- `sigil check` reads trusted paths the same way, from `--trusted` and the configuration file's [`trusted`](/reference/config/#keys); see [`sigil check`](/reference/cli/#sigil-check).

```text
teams/payments.sigil:3:8: error: module deploy.common is defined twice
  |
3 | module deploy.common: DeployApproval@1
  |        ^^^^^^^^^^^^^
  = help: the name belongs to the trusted source, defined at deploy/common.sigil:1:1; documents resolve by name, so each name has one definition
```

Why: [Why required policies need a trusted source](/understanding/bundles/#why-required-policies-need-a-trusted-source).

## File names

Nothing in the language ties a file's path to the names inside it. The [`path-matches-name`](/reference/lints/) lint warns when a file holds a document whose name doesn't match the file's path, with each `.` turned into `/` and `.sigil` appended.

| Name                  | Expected file               |
| --------------------- | --------------------------- |
| `deploy.common`       | `deploy/common.sigil`       |
| `deploy.production`   | `deploy/production.sigil`   |
| `payments.production` | `payments/production.sigil` |

- The file may sit under any directory: `policies/deploy/common.sigil` matches `deploy.common` too.
- The lint is off by default.
- It does nothing for a bundle that arrives through `policy.MapFS`. Required policies are protected by [trusted sources](#trusted-sources).
- A file holding several documents, such as `deploy.sigil` with `deploy.common` and `deploy.guardrails`, gets a warning for each document.

::: warning Planned
A prefix rule for multi-document files; see [File names for multi-document files](/project/planned/#file-names-for-multi-document-files).
:::
