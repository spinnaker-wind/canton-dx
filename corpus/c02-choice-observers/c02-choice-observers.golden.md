# C-02 normalized golden

`c02-choice-observers.normalized.golden.json` is the expected,
normalized report for `c02-choice-observers.scenario.yaml`. It was
written by hand from the visibility table, and a live run of `cdx test`
(Daml SDK 3.7.4, Dec 9, 2026) matches it byte for byte. It is not a
recording of a sandbox run. The header says
`evidenceClass: observed` only because that is the runner's default
when the field is empty; it does not mean this file was observed.

## How it was authored

Same method as `corpus/c01-create-observers/c01-create-observers.golden.md`
and the approved golden brief for C-02:

1. The expected per-party result was written by hand as a Report v1
   value (Alice, Bob, Charlie, Dave; steps `create-watchable`, `ping`,
   `close`).
2. It was passed through `artifact.Normalize` and
   `artifact.WriteNormalized` by a throwaway program kept outside the
   repository. No generator and no update flag is committed.
3. `internal/scenario/corpus_test.go` checks that `WriteNormalized` of
   the committed file is byte-identical to the file (a fixed point),
   and that its parties, step ids and assertion ids match the scenario.

## Expected visibility (events, per party)

| Step | Alice (signatory, controller) | Bob (contract observer) | Charlie (choice observer) | Dave (outsider) |
|---|---|---|---|---|
| `create-watchable` | event | event | none | none |
| `ping` (non-consuming) | event | **none (dropped)** | event | none |
| `close` (consuming) | event | event | event | none |

Derived informees (not recorded in the JSON, stated here only):
create is Alice and Bob; `Ping` is Alice and Charlie; `Close` is Alice,
Bob and Charlie. `diff.created` holds the one `Watchable` on the create
step, `diff.archived` holds it on `close`, and `ping` has neither. All
parties share the window-end offset symbol of the first party by
sorted id (`$<step>.Alice.offset`), except on the last step, `close`,
whose window end is also the end of the report's read window, so its
symbol is `$read.after`. `meta.readInterval` holds `$read.before`
and `$read.after`. Each step has one assertion
`<step>.fails` with outcome `pass`. There is no `Fails` step; the
negative cases (non-controller exercise, exercise after archival) stay
in `daml/C02Test.daml`.

## By-design divergence

Bob sees the create and the consuming archival as a contract observer
but is not informed of the non-consuming `Ping`. Charlie is only a
choice observer and never becomes a stakeholder; that ACS fact is
checked in the Daml Script test, not here.

## Where the expectations live

The scenario file has no expectation block. This golden is the
expectation: each party's expected events per step. A run is checked
against it with `cdx test --golden`, which fails (exit 1) on any byte
difference.

## Known gaps

- **Exercise events look like create events.** The approved golden
  shape records each event as `{contractId, template}` with no
  `kind`, so the `Ping` and `Close` events cannot be told apart from a
  create by the golden alone. Known follow-up; the schema is not
  changed here.
- Events keep only `contractId` and the short template
  (`C02:Watchable`). A live event also carries a package-id qualified
  template, offset, node id, witnesses, creation time and more;
  `Normalize` reduces created and exercised events to this subset
  (`artifact.ProjectObservedEvent`), and the runner fills `diff` from
  every party's view, so a live report now matches this file byte for
  byte: `cdx test --golden c02-choice-observers.normalized.golden.json
  c02-choice-observers.scenario.yaml` exits 0 (checked twice on a
  fresh sandbox, Dec 9, 2026, SDK 3.7.4).
- The `dars` path is where a `dpm build` is expected to write the
  archive; the live run read the archive from there.

## steps[].derived

Every committed step of the golden carries `derived` (informees and
witnesses). The values were written by hand from the Daml templates and SPEC
section 5, before the code that fills them (oracle rows G01 to G22 in
[docs/internal/design/m3-s10-steps-derived.md](../../docs/internal/design/m3-s10-steps-derived.md)),
and `TestCorpusGoldensDerivedOracle` checks them offline. They were not
copied from a run.
