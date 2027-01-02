# What cdx does not claim

**Who this is for / You will need.** Anyone who reads a `cdx` result (a
passing `cdx test` run, a `cdx matrix` table, a `cdx dry-run` answer, or an
MCP tool result) and wants to know what it does and does not prove. You
need nothing installed to read this page.

`cdx` is alpha. The current release is `v0.4.0`, and no part of `cdx` is
stable or supported yet. This page collects the limits that the other
pages state one by one, so that a result is not read as more than it is.

## The claims-scope sentence

Every `cdx` help text and every report carries the same claims-scope
sentence, kept as the `Scope` constant in
[`internal/claims/claims.go`](../internal/claims/claims.go) and printed
verbatim:

```text
Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

## What a passing run shows

A passing run shows that, for **this scenario**, **this party set**,
**this API query**, and **this read interval**, the visibility and
authorizer assertions held on a fresh local sandbox running the pinned
Daml SDK. It is a regression test for the Daml model.

### Multi-participant first slice (v0.4.0)

When a scenario declares `participants`, `cdx test` boots 2 to 4 distinct
local Canton participants connected to one local synchronizer inside a
single `dpm sandbox` JVM and emits a Tier `T3` report
(`meta.backend: "sandbox-multi-participant"`). Even in that mode, `cdx`
still runs locally without authentication enforcement and does **not**
cover multi-synchronizer / multi-domain routing, multi-hosted parties,
cross-participant co-signing in one step, or remote/production validator
clusters.

## What a passing run does not show

- **It is not an audit.** It checks the assertions written in the
  scenario, and nothing else.
- **It is not evidence about validators.** It says nothing about which
  validators host or see data.
- **It is not evidence about synchronizer metadata.** Routing, message
  sizes, and timing are outside what it checks.
- **It is not evidence about off-ledger leaks.** Backends, logs, PQS,
  disclosure blobs, and JWT scopes are outside what it checks.
- **It is not evidence about production privacy.** It runs on a local
  sandbox, not on a production deployment, and a different scenario,
  party set, query, or read interval can give a different result.
- **Contract-key visibility limits (v0.4.0).** Committed `fetchByKey` and `exerciseByKey` nodes are decided with the same ledger-model informee rules as by-id nodes only when the prepared node carries non-empty key maintainers that are a subset of the contract's signatories; committed exhaustive negative `lookupByKey` (`QueryByKey` with `exhaustive: true` and empty result) is decided with maintainers as the sole informees. Positive `QueryByKey` lookups, including non-exhaustive positive lookups, are also decided with the key's maintainers as the informees. A non-exhaustive `QueryByKey` with an empty result, a `Fetch` or `Exercise` with `by_key` set and no key, and any `Fetch` or `Exercise` whose key names a maintainer outside the contract's signatories remain inconclusive `UNVERIFIED-SEMANTICS:C-07` (exit `6`, never a pass); see [Scenario file format](scenario-format.md). `not_visible` and `never` still fail with `OBSERVED-PRESENT` (exit `1`) when the party read an event it must not see. A negative lookup is not evidence of global absence across parties, and duplicate keys and disclosed contracts are not covered by the live checks. The [three-participant scenarios](../examples/multi-participant-privacy/README.md#contract-keys-interfaces-and-rollbacks) add live coverage on `linux/amd64` and `linux/arm64` for `fetchByKey`, `exerciseByKey`, and positive and negative `lookupByKey` across participants, together with a planted failing twin.
- **A fetch never supports an absence pass for a party it informs (v0.4.0).** A committed `Fetch`, by contract id or by key, informs the fetched contract's signatories and the fetch's acting parties, but produces no `LEDGER_EFFECTS` event. When the prepared tree proves that the party witnesses the committed fetch, a `not_visible` assertion or `never` invariant on the fetched template fails `MODEL-PROVEN-PRESENT` (exit `1`) if the party's complete read holds no event of the template. That reason does not say that the read held an event. A `cdx matrix` cell for that party is inconclusive `MODEL-PROVEN-PRESENT`, never `not visible`. When the tree proof is incomplete, the claim stays inconclusive and never passes. An incomplete carried fetch affects only the parties it cannot decide. When the fetch's only outstanding reason is that its template cannot be matched, or every recorded reason is a verified case (C-05), and its witness list was read, a party that list does not name is not made inconclusive by that fetch. A missing or empty witness list, a C-07 fetch, or an incomplete fetch with another unverified or unknown reason still leaves every party on the template inconclusive, without relying on an earlier check. `visible` assertions are unchanged.
- **A decided rollback verdict is about ledger events only (v0.4.0).** Nodes inside a rollback no longer count toward the ledger-model view, and assertions on a template with rolled-back nodes are decided on the committed nodes and the events each party read. Such a verdict says which events of that update a party read. It covers non-effectful rollbacks only (a fetch or lookup by key inside `try`/`catch`). It does not say whether a rolled-back action left any other trace, such as disclosure recorded inside a participant. It says nothing about rolled-back creates: the Canton ledger rejects a transaction that rolls back a create (`DAML_EFFECTFUL_ROLLBACK_ERROR`), and `cdx` reports that step as failed, with its `<step>.fails` assertion `inconclusive` and the ledger error as the reason, and exits `6`.

## Limits of each command

| Command | Limit |
|---|---|
| `cdx matrix` | An inconclusive cell is never shown as `not visible`. The scenario's `expect` blocks are not evaluated; use `cdx test` for them. See [cdx matrix reference](cdx-matrix.md). |
| `cdx dry-run` | It prepares one command and never executes, submits, or signs it. The prepared-transaction hash is reported, not verified ("decoded, hash not verified"). It talks only to its own local sandbox. See [cdx dry-run reference](cdx-dry-run.md). |
| `cdx explain` | It prints catalog text for the codes in its built-in catalog. An unknown code is reported as unknown, and remote lookup is not supported. See [cdx explain reference](cdx-explain.md). |
| `cdx mcp` | It is read-only: no tool writes a file, runs a program, or connects to a network. The kernel confinement applies on Linux x86-64 (`linux/amd64`) and (since `v0.4.0`) Linux ARM64 (`linux/arm64`); other Linux architectures refuse to start, and macOS and Windows run without that filter. See [MCP server confinement](mcp.md#confinement). |
| `cdx new` | It writes files only and never runs `git` or any other program. It does not build or test the project it writes. See [cdx new reference](cdx-new.md). |

## Platforms

Only Linux runs `cdx test`: the sandbox lifecycle is implemented for
Linux only, and on any other operating system it refuses to start a
sandbox. CI builds and tests on `linux/amd64`, and a separate CI job
builds and tests on `linux/arm64`. The release dry-run builds
`linux/amd64`, `linux/arm64`, and `darwin/arm64` archives; the
`darwin/arm64` binary is built and checked, not run, in CI, and the
`linux/arm64` binary is run by the `linux/arm64` CI job. No `linux/arm64`
archive was published for `v0.3.0`; `linux/arm64` archives (including
`cdx mcp` with an `arm64` seccomp filter) are included in `v0.4.0`. See [Distribution and the module path](distribution.md).

## Releases and stability

The release dry-run script publishes nothing; it only writes local
archives. Releases are published separately on GitHub, and the current
one is `v0.4.0`. Interfaces may still change without notice. See
[Distribution and the module path](distribution.md).

## Related

- [Quickstart](quickstart.md): run `cdx test` and compare with the golden
- [CLI reference](reference/cli.md): every command, flag, and exit code
- [canton-dx overview](../README.md): project status and documentation index
