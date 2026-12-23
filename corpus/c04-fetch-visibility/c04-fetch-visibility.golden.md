# C-04 normalized golden

`c04-fetch-visibility.normalized.golden.json` is the normalized report for
`c04-fetch-visibility.scenario.yaml`. It was recorded from a live local sandbox
run (`cdx test --report`, Daml SDK 3.7.4, Dec 9, 2026) after the expected
per-party visibility below was written down from the Daml model and the case
README. The live report matched that expectation.

## How it works

Charlie is the actor of the `FetchGate` but not a stakeholder of the `Target`,
so he cannot fetch it on his own. The `read-target` step lists the Target under
`disclose`. The runner asks for the created-event blob of the `create-target`
step, keeps it in a run-private store, and sends it as a disclosed contract on
`read-target`. Without the key, the same scenario ends with the ledger refusing
the fetch (exit 6, inconclusive). The blob is never written to the report.

## Expected visibility (events, per party)

| Step | Alice (signatory) | Bob (Target observer) | Charlie (gate actor) |
|---|---|---|---|
| `create-target` | event | event | none |
| `create-gate` | event | none | event |
| `read-target` (non-consuming, fetches the Target) | event | **none** | event |

Bob is not informed of the fetch. Charlie never sees the Target create; the
Target reaches him only by disclosure. `diff.created` holds the `Target` on
`create-target` and the `FetchGate` on `create-gate`; `read-target` has no diff.
Each step has one `<step>.fails` assertion with outcome `pass`. There is no
`Fails` step; the negative cases stay in `daml/C04Test.daml`.

Offsets: each step's window-end offset is a symbol of the form `$<step>.Alice.offset`,
except on the last step, `read-target`, whose window end is also the end of the
report's read window, so its symbol is `$read.after`. `meta.readInterval` holds
`$read.before` and `$read.after`.

## Known gaps

- **A fetch is not an event.** The ledger-effects view lists the exercise of
  `ReadTarget` (recorded under the `C04:FetchGate` template, like every exercise
  event in these goldens) but not the fetch node, so the golden shows that Bob
  and Charlie see no `Target` event in `read-target`. The fetch itself is
  proved by the step committing: `ReadTarget` fails without the disclosure.
- Exercise events look like create events (no `kind`), as in C-02.
- Sandbox without authentication (#151 open item).

## steps[].derived

Every committed step of the golden carries `derived` (informees and
witnesses). The values were written by hand from the Daml templates and SPEC
section 5, before the code that fills them (oracle rows G01 to G22 in
[docs/internal/design/m3-s10-steps-derived.md](../../docs/internal/design/m3-s10-steps-derived.md)),
and `TestCorpusGoldensDerivedOracle` checks them offline. They were not
copied from a run.
