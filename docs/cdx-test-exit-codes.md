# `cdx test` exit codes and precedence

**Who this is for / You will need.** Anyone who runs `cdx test` from a
script or a CI job and branches on its exit code, and anyone changing
`cmd/cdx/testrun.go` or `internal/scenario` who must keep that contract.
You need nothing beyond this repository; reading this page does not
contact a ledger or a network.

This page describes behaviour that exists in this tree. It is the
user-facing side of the E3 exit-code harness. The harness itself,
which checks every statement in the case table below, is
[`cmd/cdx/e3_harness_test.go`](../cmd/cdx/e3_harness_test.go)
(`TestE3Harness` and its companions). The two must change together: a
change to a code or to the order of checks needs a matching change to
the harness row and to this page, and a code change needs the maintainers'
approval on #201 first.

## The table

`cdx help` prints the full exit-code table (`internal/exitcode`, `Table`).
`cdx test` uses only part of it:

| Code | Meaning | Produced by `cdx test`? |
|---|---|---|
| 0 | ok | yes: at least one assertion ran and every assertion passed |
| 1 | assertion failed | yes: at least one assertion failed, or `--golden` was given and the normalized report differs from the golden file |
| 2 | environment / prerequisite | yes: dpm, the project walk, `dpm build` that could not run, the sandbox, the report write |
| 3 | ledger rejected when success was expected | **no**. Returned only by `cdx dry-run --expect-success`, when the participant rejects the command. |
| 4 | invalid input | yes: the command line, the scenario file, the Daml project, the `--report` path, the `--golden` file |
| 5 | policy denied | **yes**, one case: `OBSERVER-RIGHTS`, a reader user whose rights are not exactly `CanReadAs` for its own party (corpus C-12). No report is written and no read is made. Otherwise reserved for the policy engine (future policy engine). |
| 6 | inconclusive | yes: nothing failed, but at least one result could not be trusted, or no assertion was evaluated at all |
| 10 | internal error | yes: a bug in cdx itself (for example a build with no scenario loader) |

An unexpected ledger rejection on a step that is not marked as expected
to fail is a **failed assertion, exit 1**, not exit 3 (#73, restated on
#201).

## Precedence

When more than one code applies, the highest in this order wins
(`exitcode.Precedence`):

```text
10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
```

Two consequences matter most in practice:

- **Environment beats invalid input (2 beats 4).** If the scenario file
  is wrong *and* the environment is broken (for example dpm is missing),
  `cdx test` exits 2 and reports the environment problem. It checks dpm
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
  `DERIVED-UNAVAILABLE`); see [scenario-format.md](scenario-format.md).
  If the ledger end moves across a prepare call, the run stops with exit 2.

After a run that produced its report, a report write failure is exit 2
(exit 4 when the report is over the size cap), and it wins over the
assertion result.

## The order of checks

`cdx test <scenario>` runs these steps in order and stops at the first
failure (see the `runTest` comment in `cmd/cdx/testrun.go` for every
detail):

1. Check the `--report` path, if one was given (the preflight from
   #235). A path that cannot be used: **exit 4** when the value, or
   what it resolves to, is the problem; **exit 2** when the filesystem
   cannot satisfy a valid path. The same check that the report path is
   not the scenario file runs again just before the write.
   Then read the `--golden` file, if one was given: missing, empty,
   not a regular file (a symbolic link, a directory, a FIFO), larger
   than the largest report cdx writes (8 MiB), or the same file as
   `--report`: **exit 4**; a file system failure on a valid path (for
   example permission denied): **exit 2**. Like the report check, this
   runs before dpm, so a mistyped path fails at once instead of after a
   build and a sandbox run.
2. Find and probe dpm. Missing, not executable, or an unsupported
   version: **exit 2**.
3. Walk up from the scenario's directory to find `daml.yaml`. A walk
   that cannot complete (a directory on the way cannot be read):
   **exit 2**. A walk that completes and finds no `daml.yaml`:
   **exit 4**.
4. Load the scenario with the strict YAML loader. Unknown key, duplicate
   key, anchors, aliases, tags, multiple documents, size or depth caps:
   **exit 4**. The loader also checks the assertion keys `expect` and
   `invariants` here, so a malformed one (an unknown key, a bad `fails`
   category, a party that is not declared, a bad template reference,
   `authorizers.minimalActAs: true`) is **exit 4** before any build. A
   well-formed assertion is evaluated after the run (see
   [scenario-format.md](scenario-format.md)): a fail is exit 1, an
   inconclusive result exit 6. If the evaluator refuses the evidence cdx
   built, that is a cdx bug: **exit 10**. No sandbox, and no `dpm build`,
   has run for an exit 4 here.
5. Run `dpm build`. dpm itself exits non-zero (your Daml does not
   compile): **exit 4**. dpm could not start, was killed by a signal,
   was canceled, or ran past its time limit: **exit 2**.
6. Validate the scenario: at least one step, unique legal step ids,
   declared parties and users, **every typed selector names an earlier
   step**, no `#` in secrets, and every listed DAR exists after the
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
   checked nothing, so it proved nothing (the
   maintainer design note for this rule is kept under `docs/internal/`). There is
   no flag that allows an empty run. A normal run is unaffected, because
   every step that runs records at least one assertion.

   The report's `meta.readInterval` is the ledger offset window
   (before, after] the runner read, from the ledger end before the first
   step to the ledger end after the last step. If the ledger end cannot be
   read before a step is submitted (or on the one trailing read after a
   last step that was not observed), the report keeps the steps that ran,
   lists the rest as `skipped`, adds an inconclusive assertion with the
   id `run.ledger-end` and a matching JUnit case, and omits the window.
   Because it is an inconclusive assertion, such a run exits **6**, never
   0. The maintainer design note on the ledger read window is kept under `docs/internal/`.

### The golden compare

A corpus scenario states its expectations in its `expect` blocks,
which `cdx test` evaluates, and in its golden. What each party is expected
to see is the sibling `<case>.normalized.golden.json`, written down from
the Daml model and matched by a live run (see the case's `golden.md` for how
each one was made). `cdx test --golden <that file>` is how a
run is checked against it:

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
The error names the step, the selector and the step id, for example:

```text
cdx: test: scenario: selector refers to a step that is not an earlier step: step "touch" refers to "$isue.created[Mod:Note]": "isue" is not an earlier step
```

These are checked: the `contract` of an exercise, and every string, at
any depth, in the `args` of a create or an exercise.

These are **not** refused before boot, and stay run-time failures
(exit 1), on purpose (E3-X02, "a typo in a substitution is a hard
failure and exits 1"):

- a selector the selector parser refuses, such as
  `$issue.creatd[Mod:Note]`;
- a selector that names an earlier step but a template that step did
  not create, such as `$issue.created[Mod:Nite]`;
- a party alias that is not declared, such as `$Alcie`.

## The step summary lines

After a run that produced a report, `cdx test` prints one stderr line per step,
then one line with the counts, before the golden line when `--golden` is given.
They are read from the report only and change no exit code.

```text
cdx: test: step "<id>": pass
cdx: test: step "<id>": fail
cdx: test: step "<id>": inconclusive
cdx: test: step "<id>": skipped
cdx: test: <n> step(s): <p> pass, <f> fail, <i> inconclusive, <s> skipped
```

A step is `skipped` when the run stopped before it. Otherwise it is the worst of
its assertions, `<id>.fails` and `<id>.observe`: `fail` beats `inconclusive`
beats `pass`. A step whose status is `failed` is `fail`. The step id is cleaned
like any other value on a stderr line. A run that stops before it has a report
(an environment or input error) prints no summary.

## The E3 case matrix

These are the cases #201 approved. Each has at least one row in
`TestE3Harness` (the row names start with the case id), except X08,
which is `TestE3X08StdoutUnwritable` plus the existing
`TestStdoutWriteFailureExitsTwo`.

| Id | Input | Exit | Harness rows |
|---|---|---|---|
| E3-X01 | passing scenario | 0 | `E3-X01 passing scenario` |
| E3-X02 | failing assertion step; a substitution typo; an unexpected rejection; a `--golden` mismatch | 1 | `E3-X02 fails step commits`, `E3-X02 unexpected rejection is 1 not 3`, `E3-X02 selector syntax typo`, `E3-X02 selector template typo`, `E3-X02 party alias typo`, `E3-X02 golden mismatch` (its passing twin is `TestE3GoldenMatchesOwnReport`) |
| E3-X03 | unknown key, duplicate step id, dangling reference, a missing `--golden` file (no sandbox) | 4 | `E3-X03 unknown key`, `E3-X03 duplicate step id`, `E3-X03 dangling reference to a missing step`, `E3-X03 dangling reference to a later step`, `E3-X03 golden file missing` |
| E3-X04 | dpm missing or not executable | 2 | `E3-X04 dpm missing`, `E3-X04 dpm not executable` |
| E3-X05 | invalid input and an environment failure together | 2 | `E3-X05 dpm missing and unknown key`, `E3-X05 dpm missing and dangling reference`, `E3-X05 build cannot start and duplicate step id`, plus `TestE3X05Precedence` |
| E3-X06 | a failed assertion and an inconclusive one | 1 | `E3-X06 fail and inconclusive from the runner`, `E3-X06 seam fail then inconclusive`, `E3-X06 seam inconclusive then fail` |
| E3-X07 | only passes and an inconclusive; a run with no assertion at all | 6 | `E3-X07 pass and inconclusive from the runner`, `E3-X07 seam pass and inconclusive`, `E3-X07 seam no assertions` |
| E3-X08 | stdout unwritable on `help` / `version` | 2, one stderr line | `TestE3X08StdoutUnwritable` |
| E3-X09 | no `daml.yaml` found | 4 | `E3-X09 no daml.yaml found` |

**E3-X09 pin.** #201 held X09 until the maintainers pinned it against the landed
project walk. This page and the harness row are that pin: a walk
that completes without finding `daml.yaml` is invalid input, exit 4, and
nothing is built or booted. A walk that cannot complete stays exit 2
(`TestRunTestProjectErrors`).

`TestE3HarnessCoversMatrix` fails if a case id loses its last row, or if
a row ever expects exit 3 or 5.

## How the harness runs

Each row calls `runTest`, the same function `cdx test` calls, with the
production strict YAML loader reading a real scenario file in a
temporary Daml project. dpm, `dpm build` and the sandbox boot are fakes,
so no JVM, network or dpm binary is needed and the harness runs in the
ordinary `go test ./...` of `./ci.sh test`. The run step is the real
runner (`runner.RunWith`) against a small in-memory ledger whose answer
each row chooses (commit, a ledger rejection, or an HTTP 503), so exits
0, 1 and 6 come from the runner's own rules. "Seam" rows replace the
runner with a fixed list of outcomes to pin the outcome-to-exit mapping
on its own.

Two rows load an in-memory scenario instead of a YAML file because they
mark a step as expected to fail through the harness's in-memory
loader instead of a YAML file. The strict YAML loader spells an
expected failure as `expect.fails` (see
[scenario-format.md](scenario-format.md#expect)). Everything after the
loader is the same for those rows.
