# How to dry-run one scenario step with `cdx dry-run`

**Who this is for / You will need.** A Daml developer who wants to see
what one step of a scenario would do on the ledger before it is
committed. You need `cdx` (for example from the [v0.3.0 release](../installation.md#install-from-the-v030-release)), a Daml project with a scenario file,
and the pinned dpm 1.1.3, Daml SDK 3.7.4, and JDK 21, the same
prerequisites as `cdx test` (see the [Quickstart](../quickstart.md)).

**Use this when:** you want the interpreted transaction tree of one step,
the parties whose authority its root action needs, and the cost estimate from the [participant](../reference/glossary.md#participant) (the Canton node that hosts your parties), without committing that step.

The examples below use corpus case C-02, which is in the repository and not in the release archive. Get a clone first (`git clone https://github.com/spinnaker-wind/canton-dx.git && cd canton-dx && git checkout v0.3.0`), with `cdx` on your `PATH`. The full reference is the [cdx dry-run reference](../cdx-dry-run.md).

## 1. Pick the step

`cdx dry-run` prepares one step of a scenario file. The step is named by
its `id`. In corpus case C-02 the steps are `create-watchable`, `ping`
and `close`:

```sh illustrative
grep -n 'id:' corpus/c02-choice-observers/c02-choice-observers.scenario.yaml
```

## 2. Prepare the step

From the repository root, with `cdx` on your `PATH`:

```sh illustrative
cdx dry-run corpus/c02-choice-observers/c02-choice-observers.scenario.yaml --step ping
echo "exit $?"
```

`cdx dry-run` builds the project, boots one throw-away local sandbox,
runs every step before `ping` for real on that sandbox only, and prepares
`ping` without submitting it. No later step runs. It prints the outcome,
the acting parties, the required authorizers, the prepared-transaction
hash (marked not verified), the transaction tree, the cost estimation and
the ledger end before and after the prepare call. Progress lines go to
standard error, prefixed `cdx: dry-run:`.

Exit 0 means the ledger answered. That includes a rejection, which is
then shown in the output. Add `--expect-success` to exit 3 instead when
the participant rejects the command.

## 3. Get the same answer as JSON

```sh illustrative
cdx dry-run corpus/c02-choice-observers/c02-choice-observers.scenario.yaml --step ping --format json
```

The JSON is one object with `schema` `cdx-dry-run/v0`. Its `normalized`
object is the run-independent view: party ids become symbolic names and
contract ids become `cid-1`, `cid-2`, so two dry-runs of the same step on
fresh sandboxes give identical `normalized` JSON.

## 4. Prepare one command without a scenario

The ad-hoc form prepares one create or one exercise against a compiled DAR.
For example, scaffold and build a `basic` project named `app`: `cdx new --template basic app`, `cd app`, `dpm build`. `dpm` writes `.daml/dist/app-0.0.1.dar`, named from `name` and `version` in `daml.yaml`. The
parties named by `--act-as` and `--party` are allocated, and in `--args` a
string `"$Name"` is replaced by the ledger id of party Name:

```sh illustrative
cdx dry-run --dar .daml/dist/app-0.0.1.dar --act-as Alice --party Bob --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob","label":"hi"}'
```

On a fresh sandbox no contract exists yet, so an ad-hoc `--exercise`
normally gets a rejection. To exercise a contract that an earlier step
created, use the scenario form.

## What a dry-run never does

- It never executes, submits, or signs the prepared transaction.
- It never talks to a remote ledger: `--endpoint` is refused with exit 4.
- It never leaves the prepared command on the ledger. It reads the ledger
  end before and after the prepare call, and fails with exit 2 if the two
  differ.

## If it does not work

| You see | Cause and fix |
|---|---|
| exit 4 | Invalid input, found before the sandbox boots: a bad flag or value, an unknown `--step`, or a refused `--args` file. It is also used when the Daml build or a setup step fails. Check the input rules in [cdx dry-run reference](../cdx-dry-run.md). |
| exit 2 | An environment problem: dpm missing or the wrong version, the sandbox failed or did not stop cleanly, or the ledger end changed across the prepare call. |
| exit 3 | The participant rejected the command and `--expect-success` was given. The output names the rejection code. Look it up in the [error catalog reference](../reference/error-catalog.md); `cdx explain` knows only the 10 codes listed there, and reports any other code, such as `COMMAND_PREPROCESSING_FAILED`, as unknown. |

## Related

- [cdx dry-run reference](../cdx-dry-run.md) — full flag, output, and exit-code specification
- [Scenario file format](../scenario-format.md) — scenario YAML keys and step ids
- [Quickstart](../quickstart.md) — scaffold a starter project and run your first `cdx` checks
