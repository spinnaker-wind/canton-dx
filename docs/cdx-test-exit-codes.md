# `cdx test` exit codes and precedence

**Who this is for / You will need.** Anyone who runs `cdx test` from a script or a CI job and branches on its exit code. You need nothing installed to read this page.

## The table

`cdx help` prints the full exit-code table.
`cdx test` uses only part of it:

| Code | Meaning | Produced by `cdx test`? |
|---|---|---|
| 0 | ok | yes: at least one assertion ran and every assertion passed |
| 1 | assertion failed | yes: at least one assertion failed, or `--golden` was given and the normalized report differs from the golden file |
| 2 | environment / prerequisite | yes: missing `dpm`, a missing Daml SDK (exit 2 in any directory), `dpm build` that could not start, sandbox start/teardown failure, or report write failure |
| 3 | ledger rejected when success was expected | **no**. Returned only by `cdx dry-run --expect-success`, when the participant rejects the command. |
| 4 | invalid input | yes: the command line, the scenario file, the Daml project, the `--report` path, or the `--golden` file |
| 5 | policy denied | **yes**, one case: `OBSERVER-RIGHTS`, a reader user whose rights are not exactly `CanReadAs` for its own party (corpus C-12). No report is written and no read is made. Otherwise reserved for future policy checks. |
| 6 | inconclusive | yes: nothing failed, but at least one result could not be trusted, or no assertion was evaluated at all. In practice this is rare: every step that runs records an automatic `<step>.fails` assertion, so even a scenario with no `expect` blocks or invariants exits `0` when every step commits. |
| 10 | internal error | yes: a bug in `cdx` itself (please report it) |

An unexpected ledger rejection on a step that is not marked as expected
to fail is a **failed assertion, exit 1**, not exit 3.

## Precedence

When more than one code applies, the highest in this order wins
(`exitcode.Precedence`):

```text
10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
```

Four consequences matter most in practice:

- **Environment beats invalid input (2 beats 4).** If the scenario file
  is wrong *and* the environment is broken (for example `dpm` is missing),
  `cdx test` exits 2 and reports the environment problem. It checks `dpm`
  and then runs `dpm build` before it trusts the scenario, so the first
  failure it reports is the environment one. Fix that, run again, and the
  scenario error (exit 4) is reported next. Invalid input never starts a
  sandbox, so an environment problem that only a running sandbox could
  reveal is not reached when the scenario is also invalid.
- **A failure beats an inconclusive result (1 beats 6).** A run that has
  a failed assertion and an inconclusive one exits 1. A run whose only
  non-passing results are inconclusive exits 6.
- **A step whose prepared transaction does not map onto its committed events
  exits 6.** The report then holds an inconclusive
  `<step>.derived` assertion (reason `DERIVED-UNMAPPED` or
  `DERIVED-UNAVAILABLE`); see [Scenario file format](scenario-format.md).
- **Ledger-end movement during prepare exits 2.** If the ledger end moves
  across a prepare call (after retries), the run stops with exit 2.

After a run that produced its report, a report write failure is exit 2
(exit 4 when the report is over the size cap), and it wins over the
assertion result.

## The order of checks

`cdx test <scenario>` runs these steps in order and stops at the first
failure (see the `runTest` comment in `cmd/cdx/testrun.go` for every
detail):

1. Preflight the output and golden paths (before running `dpm`, so a mistyped path fails at once instead of after a build and a sandbox run):
   - **1a. Check the `--report` path**, if one was given. A path that cannot be used: **exit 4** when the value, or what it resolves to, is the problem; **exit 2** when the filesystem cannot satisfy a valid path. The same check that the report path is not the scenario file runs again just before the write.
   - **1b. Read the `--golden` file**, if one was given. Missing, empty, not a regular file (a symbolic link, a directory, or a FIFO), larger than the largest report `cdx` writes (8 MiB), or the same file as `--report`: **exit 4**; a filesystem failure on a valid path (for example permission denied): **exit 2**.
2. Find and probe `dpm`. Missing, not executable, or an unsupported
   version: **exit 2**.
3. Walk up from the scenario's directory to find `daml.yaml`. A walk
   that cannot complete (a directory on the way cannot be read):
   **exit 2**. A walk that completes and finds no `daml.yaml`:
   **exit 4**.
4. Load the scenario with the strict YAML loader. Unknown key, duplicate
   key, anchors, aliases, tags, multiple documents, size or depth caps:
   **exit 4**. The loader also checks the assertion keys `expect` and
   `invariants` here, so a malformed one (an unknown key, a bad `fails`
   category, a party that is not declared, a bad template reference, or
   `authorizers.minimalActAs: true`) is **exit 4** before any build. A
   well-formed assertion is evaluated after the run (see
   [Scenario file format](scenario-format.md)): a fail is exit 1, an
   inconclusive result exit 6. If the evaluator refuses the evidence `cdx`
   built, that is a `cdx` bug: **exit 10**. No sandbox, and no `dpm build`,
   has run for an exit 4 here.
5. Run `dpm build`. `dpm` itself exits non-zero (your Daml does not
   compile): **exit 4**. `dpm` could not start, was killed by a signal,
   was canceled, or ran past its time limit: **exit 2**.
6. Validate the scenario: at least one step, unique legal step ids,
   declared parties, **every typed selector names an earlier
   step**, and every listed DAR exists after the
   build. Any failure: **exit 4**. No sandbox has been started.
7. Read the DARs: **exit 4** on failure.
8. Boot a fresh sandbox and run the steps. A sandbox or runner error
   with no report: **exit 2**.
9. Write the `--report` file, if one was asked for (see above).
10. If `--golden` was given, compare the normalized report with the
   golden file byte for byte (see [The golden compare](#the-golden-compare)).
   A difference counts as one more failed assertion.
11. Map the assertion outcomes: any fail gives **1**, otherwise any
   inconclusive gives **6**, otherwise **0**. A run that evaluated **no**
   assertion at all (an empty list of outcomes) gives **6**, never 0: it
   checked nothing, so it proved nothing. There is
   no flag that allows an empty run. A normal run is unaffected, because
   every step that runs records at least one assertion.

   The report's `meta.readInterval` is the ledger offset window
   (before, after] the runner read, from the ledger end before the first
   step to the ledger end after the last step. If the ledger end cannot be
   read before a step is submitted (or if the final read after the last
   step fails), the report keeps the steps that ran,
   lists the rest as `skipped`, adds an inconclusive assertion with the
   id `run.ledger-end` and a matching JUnit case, and omits the window.
   Because it is an inconclusive assertion, such a run exits **6**, never
   0.

### The golden compare

A corpus scenario states its expectations in its `expect` blocks,
which `cdx test` evaluates, and in its golden. Each case's expected
report is in `<case>.normalized.golden.json`, in the same folder. It
was written from the Daml model and then confirmed by a live run (see
the case's `golden.md` for how each one was made).
`cdx test --golden <that file>` is how a run is checked against it:

```sh illustrative
cdx test --golden corpus/c01-create-observers/c01-create-observers.normalized.golden.json \
  corpus/c01-create-observers/c01-create-observers.scenario.yaml
```

- The bytes compared are exactly what `--report` writes (the
  normalized report). There is no JSON-level or whitespace-tolerant
  compare: the deterministic-report check requires byte identity.
- A match prints `cdx: test: the normalized report matches the golden
  file "<path>"` and leaves the exit code to the assertions (so a match
  on a run with an inconclusive read is still exit 6).
- A mismatch prints how many golden lines were removed and report lines
  added, then at most 8 changed lines, each as `line N: - <golden
  text>` or `line N: + <report text>` (N is the line in the file the
  text comes from), and exits **1**. Add `--report` to get the whole
  report and diff it yourself.
- The golden file is never written, and the compare result is not added
  to the report, so a report written with `--golden` still matches its
  golden.

Example, after removing `observer reader` from C-01's Daml (Bob no
longer sees the note):

```text
cdx: test: the normalized report does not match the golden file "corpus/c01-create-observers/c01-create-observers.normalized.golden.json": 6 golden line(s) removed, 0 report line(s) added (- is the golden, + is this run). Write the report with --report and diff it against the golden to see every change.
cdx: test: line 32: -             "events": [
cdx: test: line 33: -               {
cdx: test: line 34: -                 "contractId": "$create-note.ObservedNote#1",
cdx: test: line 35: -                 "template": "C01:ObservedNote"
cdx: test: line 36: -               }
cdx: test: line 37: -             ],
```

The six removed lines are Bob's `events`; `cdx test` exits 1.

### Dangling references (step 6)

A typed selector reads what an *earlier* step recorded:
`$step.created[Template]`, `$step.created[Template]#N`, or
`$step.result`. A selector that parses but names a step that is not
above the step using it (a step that does not exist, the step itself,
or a later step) can never resolve, so `scenario.Validate` refuses it
before boot with `scenario.ErrDanglingRef`, and `cdx test` exits 4.
The error names the step, the selector, and the step id, for example:

```text
cdx: test: scenario: selector refers to a step that is not an earlier step: step "touch" refers to "$isue.created[Mod:Note]": "isue" is not an earlier step
```

These are checked: the `contract` of an exercise, and every string, at
any depth, in the `args` of a create or an exercise.

These are **not** refused before boot, and stay run-time failures
(exit 1), on purpose:

- a selector the selector parser refuses, such as
  `$issue.creatd[Mod:Note]`;
- a selector that names an earlier step but a template that step did
  not create, such as `$issue.created[Mod:Nite]`;
- a party alias that is not declared, such as `$Alcie`.

## The step summary lines

After a run that produced a report, `cdx test` prints one line per step
on standard error, then one line with the counts, before the golden line
when `--golden` is given. They are read from the report only and change
no exit code.

```text
cdx: test: step "<id>": pass
cdx: test: step "<id>": fail
cdx: test: step "<id>": inconclusive
cdx: test: step "<id>": skipped
cdx: test: <n> step(s): <p> pass, <f> fail, <i> inconclusive, <s> skipped
```

Each step line reflects only the step's execution status and its two
built-in runner assertions, `<id>.fails` and `<id>.observe`:

- A step is `skipped` when the run stopped before it.
- Otherwise, `cdx` starts from the step's execution status (`fail` if
  the step's status is `failed`, `pass` if it committed) and takes the
  worst of `<id>.fails` and `<id>.observe`: `fail` beats `inconclusive`
  beats `pass`.
- Step `expect.*` assertions (`visible`, `not_visible`, `authorizers`,
  and `expect.fails`) and top-level `invariants` are **not** folded into
  the step summary lines. They are recorded in the report and determine
  the run's exit code. That is why every step line can read `pass` while
  the run exits `1` or `6` because an `expect` assertion or an invariant
  failed or was inconclusive.

The step id is cleaned like any other value on a standard error line. A
run that stops before it has a report (an environment or input error)
prints no summary.
