# Troubleshooting

When a `cdx` command does not do what you expected, start with its exit code, then look at the message on standard error and, for a scenario run, at the report written with `--report`. This page lists each exit code and what to do about it, the reason codes that appear in reports and matrices, the ledger error codes, and some behaviors that surprise people the first time. The [command-line reference](reference/cli.md) lists the flags of every command.

## 1. Find the exit code

`cdx` reports its result as the exit code of the process. In a shell, read it right after the command:

```sh illustrative
cdx test scenarios/main.scenario.yaml
echo "exit $?"
```

## 2. Exit codes

`cdx help` prints this table and the precedence line.

| Exit | Meaning | Produced by |
|---|---|---|
| `0` | ok | every command |
| `1` | assertion failed | `cdx test`: an assertion failed, or the normalized report differs from the `--golden` file. `cdx matrix`: an unexplained disagreement between the observed and derived views is flagged. |
| `2` | environment or prerequisite | `dpm`, the JDK, the sandbox, a `dpm build` that could not start, a missing Daml SDK (`SDK_NOT_INSTALLED`, in any directory), a report write, a missing output directory, a `cdx mcp` workspace that is not an existing directory, or a `cdx mcp` process that could not be confined |
| `3` | ledger rejected when success was expected | only `cdx dry-run --expect-success`. `cdx test` does not produce `3`: an unexpected ledger rejection there is a failed assertion, exit `1`. |
| `4` | invalid input | the command line, the scenario file, the Daml project, a failed `dpm build` because the Daml does not compile, an output or golden path, a `cdx new` name, or a `cdx mcp` policy file |
| `5` | policy denied | `cdx test` and `cdx matrix`, in one case: `OBSERVER-RIGHTS`, a reader user whose rights are not exactly `CanReadAs` for its own party. No report is written and no read is made. |
| `6` | inconclusive | nothing failed, but at least one assertion was `inconclusive` (a result could not be trusted). Inconclusive is a failure, not a warning or a skip, and there is no option to downgrade it. |
| `10` | internal error | a bug in `cdx` itself |

When more than one code applies, the highest in this order wins:

```text
10 > 2 > 4 > 5 > 1 > 3 > 6 > 0
```

Two results follow from that order. An environment problem (`2`) is reported ahead of invalid input (`4`), so fix the environment first and run again. A failed assertion (`1`) is reported ahead of an inconclusive result (`6`). See [`cdx test` exit codes and precedence](cdx-test-exit-codes.md).

## 3. What to do for each exit code

### Exit 0

The command succeeded. For `cdx test`, at least one assertion ran and every assertion passed, and the golden matched if `--golden` was given. A passing run is a regression test for the Daml model, not an audit; see [What `cdx` does not claim](what-cdx-does-not-claim.md).

`cdx explain` also exits `0` for a well-formed code that the catalog does not hold. It then reports the code as unknown.

### Exit 1: an assertion failed, or the golden differs

1. Write the report: `cdx test --report out/run.json SCENARIO`. The directory of the report path must exist (`mkdir -p out`).
2. In the report, look at the `assertions` list for entries whose `outcome` is `fail`. The `id` names the assertion, for example `create-proposal.expect.not_visible[Carol][Main:Proposal]` or `invariants[1].never`.
3. Remember that step summary lines reflect only step execution plus `<id>.fails` and `<id>.observe`, not `expect.*` assertions or `invariants`. Every step line can still read `pass` when an assertion or invariant fails, so read the exit code and the report, not only the step lines; see [The step summary lines](cdx-test-exit-codes.md#the-step-summary-lines).
4. If the message says the normalized report does not match the golden, it lists the changed lines, with `-` for the golden and `+` for this run.

### Exit 2: environment or prerequisite

Check the prerequisites from the [Installation guide](installation.md) and confirm they are on `PATH`:

- **Release binary users:** JDK 21 (`java -version`), `dpm` 1.1.3 (`dpm --version`), and Daml SDK 3.7.4 are required for `cdx test`, `cdx matrix`, and `cdx dry-run`. Go is **not** required when you use a prebuilt release binary.
- **Source-build and contributor users:** you also need the pinned Go 1.27.5 toolchain (`GOTOOLCHAIN=local`).

A missing directory for `--report` or `--junit` is also exit `2`. For `cdx mcp`, exit `2` means the workspace is not an existing directory, or the process could not be confined: on Linux architectures other than `linux/amd64` and `linux/arm64` (since `v0.4.0`), `cdx mcp` refuses to start. If a corporate proxy or firewall returns HTTP 403 from the Daml SDK registry (`europe-docker.pkg.dev`), check your network/proxy allowlist before retrying the SDK install.

If `dpm` 1.1.3 is installed but Daml SDK 3.7.4 is missing (`SDK_NOT_INSTALLED`), `cdx` exits `2` in any directory and tells you to run the full digest-checked install sequence in [Installation step 4](installation.md#4-install-dpm-and-the-daml-sdk) (`./ci.sh dpm-cli`, `./ci.sh sdk-precheck`, `./ci.sh sdk-install`, `./ci.sh sdk-precheck`, `./ci.sh sdk-postcheck`), or to set `DPM_HOME` to the directory that holds the SDK (when it lives outside `~/.dpm`). Do not follow `dpm`'s own bare `dpm install 3.7.4` suggestion, because it skips digest checks.

`CDX_DPM` names the `dpm` program that `cdx test`, `cdx matrix`, and `cdx dry-run` use. When `CDX_DPM` is set, `cdx` runs that program; when it is unset, `cdx` uses the first `dpm` on `PATH`. Set it to the absolute path of `dpm` 1.1.3 when `dpm` is not on `PATH` or when you have more than one `dpm`. `cdx` prints the `dpm` it uses, for example `using dpm "/path/to/dpm" (version 1.1.3)`.

### Exit 3: ledger rejected when success was expected

Only `cdx dry-run --expect-success` produces exit `3`, when the participant rejects the prepared command. Without `--expect-success`, a rejection is an answer and the dry-run exits `0`. To read what a rejection code means, look it up in the [error catalog reference](reference/error-catalog.md). `cdx explain` knows only the 10 codes listed there; for any other code it prints `Unknown error code`.

### Exit 4: invalid input

The message on standard error names the problem. Common cases:

| Message or case | Fix |
|---|---|
| `scenario: unknown YAML key` | A key is misspelled or in the wrong place. The message lists the keys allowed there and the line. See [Scenario file format](scenario-format.md). |
| `scenario: unsupported feature: authorizers.minimalActAs is not supported yet` | Remove `minimalActAs: true` and use `exactly` or `includes`. |
| `scenario: unknown party` | Declare the party in `parties`, or fix the spelling. |
| A selector refers to a step that is not an earlier step | A selector such as `$step.created[Module:Template]` must name a step above the one that uses it. |
| A `--report`, `--junit`, or `--golden` path is refused | See the path rules in [How to run `cdx` in CI](how-to/run-in-ci.md) and [Output paths](output-paths.md). |
| `cdx new`: the name is invalid or already exists | Choose another name. `cdx new` changes nothing in that case. See [`cdx new`](cdx-new.md). |
| `cdx dry-run`: a setup step failed | An earlier step in the scenario failed. This includes an earlier step with `expect.fails`, which `cdx dry-run` still treats as a failed setup step. Preview a step whose earlier steps all succeed. |
| `cdx mcp: policy file rejected` | The policy file must be an absolute path to a regular file and must follow [`schemas/policy.v1.json`](../schemas/policy.v1.json). |
| `cdx mcp` and `MCPGODEBUG` | Unset `MCPGODEBUG`. `cdx mcp` refuses to start while it is set. |

### Exit 5: policy denied

`OBSERVER-RIGHTS` means a reader user holds more than `CanReadAs` for its own party. `cdx` refuses to observe anything, makes no read, writes no report, and exits `5`.

### Exit 6: inconclusive

Nothing failed, but at least one assertion ended `inconclusive` because the evidence could not be trusted (for example, an incomplete read, an observed/derived disagreement, an unmapped or unavailable derived view, unverified semantics, or an interrupted step). A scenario with no `expect` blocks or invariants still checks that each step commits, so it exits `0` when every step commits. Read the `reason` of each inconclusive assertion in the report (section 4). An expected failure that ends with a ledger code `cdx` does not map to a category, such as `DAML_FAILURE`, is one common cause; see [Ledger error codes](#5-ledger-error-codes).

### Exit 10: internal error

A bug in `cdx` itself. Keep the command line, the exit code, and the message. Remove any secrets from them, and include them when you report the problem.

## 4. Reason codes in reports and matrices

An assertion that is not `pass` carries a `reason`. `cdx matrix` shows the same reasons in cells marked `inconclusive (<reason>)`.

| Reason | Meaning | Where to read more |
|---|---|---|
| `OBSERVED-PRESENT` | The party saw a template it must not see. | [Scenario file format](scenario-format.md#what-cdx-test-does-with-assertions-today) |
| `MODEL-PROVEN-PRESENT` | The prepared transaction tree proves that the party witnesses a committed fetch of a template that a `not_visible` or `never` claim says the party does not see. The claim fails (exit `1`). This reason does not say that the party's read held an event. A matrix cell with this reason is inconclusive, not `visible`. | [Scenario file format](scenario-format.md#what-cdx-test-does-with-assertions-today) |
| `OBSERVED-ABSENT` | The party did not see a template it must see, and the ledger model agrees. | same |
| `AUTHORIZERS-MISMATCH` | The root authorizer set differs from `exactly`, or does not contain `includes`. | same |
| `STEP-COMMITTED`, `CATEGORY-MISMATCH` | A step with `expect.fails` committed, or was rejected for another category. | same |
| `CATEGORY-UNKNOWN` | A step with `expect.fails` was rejected with a ledger code that `cdx` does not map to a category. Inconclusive. | same |
| `DERIVED-MISMATCH` | The party's read and the ledger model disagree. Inconclusive. | [How `cdx` decides visibility](concepts/how-cdx-decides-visibility.md) |
| `CDX-W-DERIVED-MISMATCH` | A diagnostic on an assertion, and the `*` mark in a matrix, when the two views disagree. | [`cdx matrix` reference](cdx-matrix.md) |
| `INCOMPLETE-READ:<why>` | The party's read did not complete, so absence cannot be trusted. | [`cdx matrix` reference](cdx-matrix.md) |
| `UNCONFIRMED-COMMIT` | The commit was not confirmed. | same |
| `DERIVED-UNMAPPED`, `DERIVED-UNAVAILABLE` | The prepared transaction of a step did not map onto its committed events, or no derived view exists. The report gets an inconclusive `<step>.derived` assertion, so the run exits `6`. | [Scenario file format](scenario-format.md) |
| `AMBIGUOUS-TEMPLATE` | A template could not be matched to one candidate. | [`cdx matrix` reference](cdx-matrix.md) |
| `UNVERIFIED-SEMANTICS:<case>` | Semantics that are not verified for that kind of case. | [Scenario file format](scenario-format.md#what-cdx-test-does-with-assertions-today) |
| `STEP-NOT-RUN` | The step did not run; its matrix cells are inconclusive. | [`cdx matrix` reference](cdx-matrix.md) |
| `OBSERVER-RIGHTS` | See exit `5`. | above |

## 5. Ledger error codes

Ledger error codes come from Canton or Daml when the ledger rejects a command. They are not the same as the reason codes above, which come from `cdx`. `cdx` uses **two separate tables** for ledger error codes: the `cdx explain` catalog and the `cdx test` `expect.fails` category map.

### `cdx explain` catalog (10 codes)

`cdx explain <code|file|->` explains a ledger error code from this built-in catalog. It does not explain a failed visibility assertion.

`cdx explain` stays an offline catalog of Canton and Daml ledger error codes. It does not replay a transaction or show the values inside it. For witness explanations, use the separate `dpm trace` plugin; see [Using `dpm trace` next to `cdx`](dpm-trace-interop.md). A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387). It is not part of the pinned `dpm` 1.1.3 toolchain, and `cdx` does not include a value-level debugger.

| Code | `cdx explain` category |
|---|---|
| `UNAUTHENTICATED` | `authorization` |
| `PERMISSION_DENIED` | `authorization` |
| `DAML_AUTHORIZATION_ERROR` | `authorization` |
| `CONTRACT_NOT_FOUND` | `not_found` |
| `LOCAL_VERDICT_LOCKED_CONTRACTS` | `contention` (note: sequential `cdx test` scenarios cannot normally trigger lock contention on their own) |
| `CONTRACT_NOT_ACTIVE` | `interpretation` |
| `TEMPLATE_PRECONDITION_VIOLATED` | `interpretation` |
| `UNHANDLED_EXCEPTION` | `interpretation` |
| `PACKAGE_SELECTION_FAILED` | `environment` |
| `PACKAGE_NOT_FOUND` | `environment` |

The cause and the fix for each code are in the [error catalog reference](reference/error-catalog.md). See also [How to explain a ledger error](how-to/explain-an-error.md) and [`cdx explain`](cdx-explain.md).

### `cdx test` `expect.fails` category map

For a step with `expect.fails`, `cdx test` maps the ledger's rejection code to a category using this smaller table:

| Ledger rejection code | `expect.fails` category |
|---|---|
| `DAML_AUTHORIZATION_ERROR` | `authorization` |
| `LOCAL_VERDICT_LOCKED_CONTRACTS` | `contention` |
| `CONTRACT_NOT_FOUND` | `not_found` |
| `CONTRACT_NOT_ACTIVE` | `interpretation` |
| `DAML_INTERPRETATION_ERROR` | `interpretation` |
| `UNHANDLED_EXCEPTION` | `interpretation` |
| `INTERPRETATION_USER_ERROR` | `interpretation` |
| `TEMPLATE_PRECONDITION_VIOLATED` | `interpretation` |

Every ledger rejection code in the `cdx explain` catalog maps to the same category in `expect.fails`. (`UNAUTHENTICATED` and `PERMISSION_DENIED` are authentication/configuration failures, so on a step with `expect.fails` they produce a hard failure rather than a passing rejection; `PACKAGE_SELECTION_FAILED` and `PACKAGE_NOT_FOUND` are environment errors.)

A rejected step whose code is outside the `expect.fails` table gives `CATEGORY-UNKNOWN`, which is inconclusive (exit `6`). Two other codes are not counted as ledger rejections at all: `DAML_FAILURE`, which a failed `assertMsg`, a violated `ensure` clause, or a numeric overflow can return, and `LOCAL_VERDICT_INACTIVE_CONTRACTS`, which a command on an archived contract can return. For a step with `expect.fails`, the report then marks `<step>.fails` inconclusive and quotes the ledger answer, including `code=DAML_FAILURE` or `code=LOCAL_VERDICT_INACTIVE_CONTRACTS`, and marks `<step>.expect.fails` inconclusive with `STEP-NOT-RUN`. The run exits `6`, and the report does not say `CATEGORY-UNKNOWN` for these two codes. Test those negative paths with Daml Script instead.

## 6. Behaviors that surprise first-time users

- **A selector picks a contract by template.** `$step.created[Module:Template]` refers to the contract of that template that the step created; if the step created several, add `#N` to pick one.
- **`never` covers a whole template.** `never` can't tell one owner's contracts from another's. To check that Alice can't use Bob's contract, add a step where Alice tries and expect it to fail with category `authorization`. To check visibility at one step, use `not_visible`.
- **Scenarios cannot move ledger time.** There is no scenario key for time, so test time-dependent behavior, such as interest accrual, with Daml Script and `passTime`.
- **Dry-run JSON changes when the DAR changes.** The `normalized` JSON of `cdx dry-run --format json` records each `templateId` with its package id. After a rebuild that changes the package id, compare the output and check whether only package ids differ before you update a saved copy.
- **A dry-run stops at an earlier expected failure.** The steps before the target run as required successes, even when one of them carries `expect.fails`. Choose a target whose earlier steps all succeed.

## 7. Installation messages

The installation guide lists its own messages in [Troubleshooting](installation.md#troubleshooting), for example `DPM_REGISTRY` set to a different value, or `java` not found. The [Quickstart](quickstart.md#if-it-does-not-work) lists more.

## Where to go next

- **Walk through a failing run:** [Tutorial 3: debug a failing run](tutorials/03-debug-a-failing-run.md).
- **Keep the report when CI fails:** [How to run `cdx` in CI](how-to/run-in-ci.md).
- **Common questions:** the [FAQ](faq.md).
