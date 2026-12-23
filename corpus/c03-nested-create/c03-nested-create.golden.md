# C-03 normalized golden

`c03-nested-create.normalized.golden.json` is the normalized report for
`c03-nested-create.scenario.yaml`. It was recorded from a live local
sandbox run (`cdx test --report`, Daml SDK 3.7.4, Dec 9, 2026) after the
expected per-party visibility below was written down from the Daml model
and the case README. The live report matched that expectation, and the
file is kept as the golden.

## How it was authored

1. The expectation (the table below) came first, from `daml/C03.daml`
   and the README.
2. The scenario ran on a fresh sandbox and wrote its normalized report;
   the events, diffs and symbols were compared with the expectation by
   hand.
3. That report is the committed file. `internal/scenario/corpus_test.go`
   checks that it is a fixed point of `artifact.WriteNormalized` and that
   its parties, step ids and assertion ids match the scenario.
   `TestC03ExpectedVisibility` pins the visibility table.
4. A run is checked against it with `cdx test --golden`, which fails
   (exit 1) on any byte difference.

## Expected visibility (events, per party)

| Step | Alice (signatory, controller) | Bob (choice observer) | Carol (outsider) |
|---|---|---|---|
| `create-parent` | event | none | none |
| `spawn-child` (non-consuming) | events | events | none |

`diff.created` holds the `Parent` on `create-parent` and the `Child` on
`spawn-child`; nothing is archived. All parties share the window-end
offset symbol of the first party by sorted id (`$<step>.Alice.offset`),
except on the last step, `spawn-child`, whose window end is also the end
of the report's read window, so its symbol is `$read.after`.
`meta.readInterval` holds `$read.before` and `$read.after`
Each step has one assertion `<step>.fails` with outcome `pass`. There is
no `Fails` step.

## Witness closure

Bob is a choice observer of `SpawnChild`, not a stakeholder of `Parent`
or `Child`. He sees nothing of the `Parent` create. He is informed of the
exercise and is a witness of the nested `Child` create, so both events
appear in his view of `spawn-child`. Carol is not informed of anything.
That Bob is not a stakeholder (he is absent from the ACS) is checked by
the Daml Script test, not here.

## Known gaps

- **Exercise events look like create events.** Each event is recorded as
  `{contractId, template}` with no `kind`, so the `SpawnChild` exercise
  appears as an event with the `C03:Parent` template and cannot be told
  apart from a create by the golden alone. Known follow-up, same as C-02;
  the schema is not changed here.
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
