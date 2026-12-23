# C-10 normalized golden

`c10-propose-accept.normalized.golden.json` is the normalized report for
`c10-propose-accept.scenario.yaml`. It was recorded from a live local
sandbox run (`cdx test --report`, Daml SDK 3.7.4, Dec 9, 2026) after the
expected per-party visibility below was written down from the Daml model
and the case README. The live report matched that expectation, and the
file is kept as the golden.

## How it was authored

1. The expectation (the table below) came first, from
   `daml/C10.daml` and the README.
2. The scenario ran on a fresh sandbox and wrote its normalized report;
   the events, diffs and symbols were compared with the expectation by
   hand.
3. That report is the committed file. `internal/scenario/corpus_test.go`
   checks that it is a fixed point of `artifact.WriteNormalized` and that
   its parties, step ids and assertion ids match the scenario.
   `TestC10ExpectedVisibility` pins the visibility table.
4. A run is checked against it with `cdx test --golden`, which fails
   (exit 1) on any byte difference.

## Expected visibility (events, per party)

| Step | Alice (proposer, signatory) | Bob (accepter, contract observer) | Carol (outsider) |
|---|---|---|---|
| `create-proposal` | event | event | none |
| `accept` (consuming, by Bob) | events | events | none |

`diff.created` holds the `Proposal` on `create-proposal`. On `accept`,
`diff.archived` holds the `Proposal` and `diff.created` holds the
`Agreement`. All parties share the window-end offset symbol of the first
party by sorted id (`$<step>.Alice.offset`), except on the last step,
`accept`, whose window end is also the end of the report's read window,
so its symbol is `$read.after`. `meta.readInterval` holds
`$read.before` and `$read.after`. Each step has one assertion
`<step>.fails` with outcome `pass`. There is no `Fails` step; the
negative case (Alice cannot exercise `Accept`) stays in
`daml/C10Test.daml`.

## By-design divergence

Bob, the accepter, is a contract observer of the `Proposal` and so a
stakeholder; his `accept` view holds the archived `Proposal` and the new
`Agreement`, the same as Alice's. Carol never sees either contract.

## Known gaps

- **Exercise events look like create events.** Each event is recorded as
  `{contractId, template}` with no `kind`, so the `Accept` exercise cannot
  be told apart from a create by the golden alone. Known follow-up, same
  as C-02; the schema is not changed here.
- Events keep only `contractId` and the short template. A live event
  also carries a package-id qualified template, offset, node id,
  witnesses and creation time, which `Normalize` reduces away.
- This is a sandbox run without authentication (#151 open item); views are
  scoped by the party filter and the observer's witness check.

## steps[].derived

Every committed step of the golden carries `derived` (informees and
witnesses). The values were written by hand from the Daml templates and SPEC
section 5, before the code that fills them (oracle rows G01 to G22 in
[docs/internal/design/m3-s10-steps-derived.md](../../docs/internal/design/m3-s10-steps-derived.md)),
and `TestCorpusGoldensDerivedOracle` checks them offline. They were not
copied from a run.
