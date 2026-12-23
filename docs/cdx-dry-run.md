# cdx dry-run

**Who this is for:** Daml developers who want to see what one command would do on a ledger before they commit it, and contributors who maintain the command. **You will need:** a Daml project (a directory with a `daml.yaml`), `dpm` 1.1.3 with the Daml SDK 3.7.4, and Java 21: the same prerequisites as `cdx test` ([quickstart](quickstart.md)).

`cdx dry-run` prepares **one** Daml command on a **throw-away local sandbox** and shows what the ledger would do with it, without committing it:

- the **interpreted transaction tree**: every create, exercise and fetch the command would cause, with signatories, stakeholders, acting parties and choice observers;
- the **required authorizers**: the parties whose authority the *root* action needs (the signatories of a create; the acting parties, that is the controllers, of an exercise or fetch);
- the participant's **cost estimation** (traffic cost), shown as given and marked volatile.

It uses the Ledger API interactive-submission **prepare** endpoint (Tier 1 in the specification). Prepare interprets the command and returns the transaction an external signer would sign; cdx decodes that transaction with its fail-closed decoder (`internal/prepared`) and prints it. The output always says **"decoded, hash not verified"**: cdx does not recompute the prepared-transaction hash in this version.

## What it never does

- It **never executes, submits or signs** the prepared transaction. The code has no execute path; a test (`TestNoExecutePath`) fails if one is added.
- It **never talks to a remote ledger**. `--endpoint` is refused with exit 4 before anything starts. Remote endpoints are planned for a future release.
- It **never moves the ledger with the prepared command**. cdx reads the ledger end immediately before and immediately after the prepare call. If the two offsets differ, the run fails (exit 2) and no result is printed.
- It sends no token: the throw-away sandbox runs with Ledger API authorization off.

## The two forms

### Scenario form

    cdx dry-run SCENARIO --step ID

SCENARIO is a scenario file (the same format as `cdx test`, read by the same hardened loader). cdx builds the project, boots one sandbox, uploads the scenario's DARs, allocates its parties, and runs every step **before** ID for real, on the throw-away sandbox only, so step ID can use the contracts they created. Step ID itself is **prepared, not submitted**, and no later step runs. If an earlier step fails its own expectation, the dry-run stops: exit 4 when the step failed, exit 2 when the ledger never answered.

### Ad-hoc form

    cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --create TEMPLATE [--args JSON|@FILE]
    cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --exercise CONTRACT_ID --choice CHOICE [--template TEMPLATE] [--args JSON|@FILE]

cdx builds the project (found from `--project DIR` or the nearest directory with a `daml.yaml` at or above the current one), boots a sandbox, uploads the DAR (a path relative to the project), allocates every party named by `--act-as` and `--party`, and prepares one create or one exercise.

- In `--args`, a string that is exactly `$Name` is replaced by the ledger id of party Name. Every such Name must be declared with `--act-as` or `--party`. A string starting with `$` that is not a valid party name is refused, so a typo cannot silently become text.
- On a fresh sandbox no contract exists yet, so an ad-hoc `--exercise` normally gets a rejection (for example `COMMAND_PREPROCESSING_FAILED` or `CONTRACT_NOT_FOUND`). That is still an answer (exit 0). To exercise a contract that a create made, use the scenario form.

Example (illustrative; it needs a built project whose package is named `app`):

    cdx dry-run --dar .daml/dist/app-0.1.0.dar --act-as Alice --party Bob --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob","body":"hi"}'

## Input rules (checked before anything starts)

Every check below runs before dpm is probed, before the build and before the sandbox boots. A failure is exit 4.

| Input | Rule |
|---|---|
| `--create`, `--template` | A fully qualified template id: `#package-name:Module.Path:Template` or `<64-hex package id>:Module.Path:Template`. Names are a letter or `_`, then letters, digits or `_`. At most 512 bytes. An unqualified `Module:Template` is refused: the participant cannot resolve it, and cdx does not guess. |
| `--exercise` | A contract id: lowercase hex of even length starting with `00` (then at least 32 bytes) or `01`; at most 512 characters. Only the shape is checked; a well-formed id that does not exist is sent, and the rejection is the answer. |
| `--choice` | One Daml name, at most 256 bytes. |
| `--act-as`, `--party` | Symbolic names: a letter, then letters, digits, `_` or `-`; at most 64 bytes; no name twice. Repeat the flag or separate names with commas. |
| `--args` | Exactly one JSON object; at most 256 KiB; valid UTF-8; no duplicate key in any object; nesting at most 64 levels; nothing after the object. Numbers keep their exact text (no rounding through floating point). |
| `--args @FILE` | FILE is read through cdx's confined reader (`safeio.ReadFile`): a relative path under the current directory, no `..`, no symbolic link out of the directory, regular files only, at most 256 KiB. A missing or refused file is exit 4; a file that exists but cannot be read is exit 2. |
| `--endpoint` | Always refused (exit 4). |
| `--format` | `text` (default) or `json`. |

The command sent to prepare is always encoded by Go's `encoding/json` from typed structures, never by joining strings, so a value containing a quote, backslash or control character is escaped, not interpreted. In the scenario form, the command the scenario runner built is decoded strictly into the same structures and checked against the same grammar before it is sent.

## Output

**Text** (default) goes to standard output: the outcome, a rejection code if any, the acting parties, the required authorizers, the hash (not verified), the tree, the cost estimation and the two ledger-end offsets. Parties are shown by their symbolic names. Progress lines go to standard error, prefixed `cdx: dry-run:`.

**JSON** (`--format json`) is one object with `schema` `cdx-dry-run/v0` (not `report.v1`; the shape may still change), `status`, `mode`, `step`, `outcome` (`interpretable` or `rejected`), `rejection` (`code`, `httpStatus`), `actAs`, `requiredAuthorizers`, `tree`, `preparedTransactionHash`, `costEstimation`, `ledgerEnd` (`before`, `after`), `normalized` and `claimsScope`.

The **`normalized`** object is the run-independent view: party ids are replaced by symbolic names (unknown ones by `party-1`, `party-2` and so on), contract ids by `cid-1`, `cid-2` in first-seen order, and the command id, hash, ledger offsets and cost estimation are left out. Two dry-runs of the same command on fresh sandboxes must produce identical `normalized` JSON; the `dry-run-check` step of the `sdk` CI job runs every target twice on real sandboxes and compares the two views (see [ci-process-hardening.md](ci-process-hardening.md), section 9).

Every string that came from the participant, the DAR or the user is passed through cdx's sanitizer before it is printed: terminal escape sequences, bidirectional overrides and invisible characters are removed. The participant's free-text error cause is never printed, only its allowlisted error code. Run `cdx explain CODE` for the likely cause.

## Exit codes (SPEC section 7)

| Exit | Meaning |
|---|---|
| 0 | Answered: the command is interpretable, **or** the participant rejected it and `--expect-success` was not given (the rejection is in the output). |
| 3 | The participant rejected the command and `--expect-success` was given. |
| 2 | Environment: dpm missing or the wrong version, the build could not run, the sandbox failed or did not stop cleanly, a ledger-end read failed, **the ledger end changed across the prepare call**, the participant answered without a ledger decision (401, 403, 429, 5xx, transport errors), the prepared transaction could not be decoded (fail closed), or a setup step in the scenario form never got an answer. |
| 4 | Invalid input, always detected before the sandbox boots (see the table above), plus a Daml build failure, an unknown `--step`, and a setup step that failed. |
| 10 | Internal error (a bug in cdx). |

**Exit 5 (policy denied) is not used in this version.** No policy rule applies to a local dry-run while sandbox authorization is off and remote endpoints are refused. If a policy case appears later, its design note names it.

A rejection counts as an answer only for a **closed list** of participant error codes:

- HTTP 400 or 409 with one of `DAML_AUTHORIZATION_ERROR`, `COMMAND_PREPROCESSING_FAILED`, `DAML_INTERPRETATION_ERROR`, `UNHANDLED_EXCEPTION`, `INTERPRETATION_USER_ERROR`, `TEMPLATE_PRECONDITION_VIOLATED`, `DUPLICATE_CONTRACT_KEY`, `INCONSISTENT_CONTRACT_KEY` or `CONTRACT_NOT_ACTIVE`;
- HTTP 404 with exactly `CONTRACT_NOT_FOUND`.

Every other answer is environment (exit 2): a 400 with a request-format code such as `INVALID_ARGUMENT` or `MISSING_FIELD`, a transient code such as `LOCAL_VERDICT_LOCKED_CONTRACTS`, an unknown code, or a 400, 404 or 409 with no code. The two answers observed from the real 3.7.4 sandbox (HTTP 400 `DAML_AUTHORIZATION_ERROR` and HTTP 400 `COMMAND_PREPROCESSING_FAILED`) are in the list, and the unit tests feed those real response files through the real ledger client to prove it. The list is `rejectionCode` in `internal/dryrun/prepare.go`; a test pins its exact content.

## Sandbox safety

The sandbox is the same one `cdx test` uses (`internal/lifecycle`, `internal/backend/sandbox`): random loopback ports; a check that every socket of the process group is loopback, at start and again before stop; the Java advisory flag `-XX:-UseBASE64Intrinsics` forced on the JVM (the J4S flag; the sandbox refuses to start if the JVM did not pick it up); `DPM_AUTO_INSTALL=false` for the build; and teardown on return, error, panic, Ctrl-C and SIGTERM. Teardown kills the whole process group, reaps it, checks the ports are free and removes the temp directory. A teardown failure is exit 2 even when the dry-run answered (the answer is still printed). The `dry-run-check` step of the `sdk` CI job runs the repository-level orphan check after its dry-runs, so a leftover `dpm`, `canton` or `java` process fails CI.

## Limits of this version

- One command per run; `minimalActAs` is not supported (plan Q-this version-6).
- The prepare user is the default local user `cdx`, the same user the scenario runner submits as.
- Scenario steps that name a `user` are refused, as in `cdx test`.
- In the scenario form, the step to prepare is recognised by its position and by its command id (the run id, a hyphen, then exactly the step id). If a submit *before* that position already carries the target's own command id, the run fails closed instead of committing what may be the target. An earlier step whose id merely ends with the target id after a hyphen (for example `pre-arch` before `arch`) is a different step and runs normally.
- The hash is reported, not verified.

## For contributors: where the code is

| Path | What it does |
|---|---|
| `cmd/cdx/dryruncmd.go` | Flags, the pre-boot checks, the pipeline (dpm, project, build, boot) and the exit mapping. |
| `internal/dryrun/grammar.go` | Template id, choice, contract id and party name grammars. |
| `internal/dryrun/args.go` | Strict `--args` parsing, the confined `@FILE` read, `$Name` substitution. |
| `internal/dryrun/command.go` | The typed command structures and strict re-encoding of runner-built commands. |
| `internal/dryrun/prepare.go` | The ledger-end bracket around prepare and the classification of the answer. |
| `internal/dryrun/intercept.go` | Scenario form: commits the earlier steps through the unchanged scenario runner and captures the target step instead of submitting it. |
| `internal/dryrun/report.go` | Required authorizers, normalization, text and JSON output. |
| `internal/ledger/synchronizers.go` | `ConnectedSynchronizer`: the one synchronizer id prepare needs. |

What the unit tests prove without a sandbox, and what only the live `dry-run-check` CI step or a real sandbox can prove, is listed at the top of `internal/dryrun/dryrun_test.go` and `cmd/cdx/dryruncmd_test.go`.
