# C-01 normalized golden

`c01-create-observers.normalized.golden.json` is the expected,
normalized report for `c01-create-observers.scenario.yaml`. It was
written by hand from the visibility table, and a live run of `cdx test`
(Daml SDK 3.7.4, Dec 9, 2026) matches it byte for byte. It is not a
recording of a sandbox run.

The report header inside the golden says `evidenceClass: observed`.
That is only the runner's default when the field is empty; it
does not mean this file was observed.

## How it was authored

1. The expected per-party result was written by hand as a Report v1
   value: Alice and Bob each see one created `ObservedNote`, Carol
   sees no event.
2. That value was passed through `artifact.Normalize` and
   `artifact.WriteNormalized` by a throwaway program kept outside the
   repository. No generator and no update flag is committed.
3. A second `WriteNormalized` of the same report, and
   `WriteNormalized` of the committed file read back into a Report,
   are byte-identical (a fixed point).

The pre-normalized report and the throwaway program that produced
this file are not in the repository. What can be checked in-tree is
that `WriteNormalized` of the committed golden is a fixed point:
decode the file, write it again, and compare with `cmp`. Do not
produce this file from a test run.

## What is in the golden

- One step, `create-note`, status `ok`, no failing step.
- `diff.created` holds the one `ObservedNote`, so the contract id is
  symbolized as `$create-note.ObservedNote#1`. Normalize symbolizes
  contract ids only from `diff` or `normalizedTree`, never from
  `observed` alone.
- Every party shares the offset symbol `$read.after`, because the
  runner records the same window-end offset for each party, and with
  one step that offset is also the end of the report's read window.
  Normalize names the meta window first, so the window symbol wins over
  `$create-note.Alice.offset`.
- One runner assertion, `create-note.fails`, outcome `pass`.
- `meta.readInterval` is `before` `$read.before` and `after`
  `$read.after`: the runner reads the ledger end before the first
  step and after the last step (see
  `docs/internal/design/m2-70-part4-read-interval.md`).

## Where the expectations live

The scenario file has no expectation block. This golden is the
expectation: Alice and Bob see the note, Carol sees nothing. A run is
checked against it with
`cdx test --golden c01-create-observers.normalized.golden.json c01-create-observers.scenario.yaml`,
which fails (exit 1) on any byte difference.

## Known divergences from a live report

None remain. A live event carries a package-id qualified template id,
offset, node id, witness parties, creation time and more; `Normalize`
reduces it to `contractId` and the short template
(`artifact.ProjectObservedEvent`), and the runner fills `diff` from
every party's view, so the contract id is symbolized. A live
`cdx test --golden` run matches this file byte for byte (checked twice
on a fresh sandbox, Dec 9, 2026, SDK 3.7.4), and a copy of C-01 whose
Daml drops `observer reader` fails with exit 1 on Bob's missing event.

- Derived informees for this create are Alice and Bob. They are not
  recorded in the JSON; witnesses are not stated for this create and
  are not invented here.
- The `dars` path in the scenario is where a `dpm build` is expected
  to write the archive. The live run read the archive from there.

## Not covered here

The scenario file is read by the strict YAML loader
(`scenario.YAMLLoader`) and checked by `internal/scenario/corpus_test.go`.
Other corpus cases have their own golden.md.

## steps[].derived

Every committed step of the golden carries `derived` (informees and
witnesses). The values were written by hand from the Daml templates and SPEC
section 5, before the code that fills them (oracle rows G01 to G22 in
[docs/internal/design/m3-s10-steps-derived.md](../../docs/internal/design/m3-s10-steps-derived.md)),
and `TestCorpusGoldensDerivedOracle` checks them offline. They were not
copied from a run.
