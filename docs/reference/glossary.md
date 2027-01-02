# Glossary

This glossary explains, in plain English, the Canton, Daml, and `cdx` terms that the rest of the documentation uses. Each entry gives the meaning in one or two sentences and points to the page where the term is used in practice. Terms are listed alphabetically.

## Active contract set (ACS)

The set of contracts that currently exist and have not been archived, as seen by one party. Daml Script queries read the ACS, whereas `cdx` also observes transaction-level events such as divulgence. See [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md).

## Authorizers

The set of parties whose authority a step's root ledger action requires (the signatories of a `create`, or the acting parties of an `exercise`). Scenarios check this set with `expect.authorizers` (`exactly` or `includes`). See [Scenario file format](../scenario-format.md).

## Choice observer

A party named in a choice's `observer` clause. A choice observer is informed of that exercise (and any actions nested inside it) without being a stakeholder of the contract. See [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md).

## Claims scope

The boundary statement printed in `cdx` help and reports: a passing run is a deterministic regression test for ledger-model visibility in your Daml model, not a production privacy audit. See [What `cdx` does not claim](../what-cdx-does-not-claim.md).

## Consuming choice

A choice that archives the contract it is exercised on. This is the default in Daml. A consuming exercise informs the stakeholders of the exercised contract, so its contract observers can witness contracts created inside it. See [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md).

## Corpus

The set of small Daml conformance scenarios under `corpus/` (C-01 through C-12) that demonstrate and pin down specific Canton visibility rules. See the [conformance corpus](../../corpus/README.md).

## DAR

A Daml archive: the compiled form of a Daml package, written by `dpm build` under `.daml/dist/`. A scenario lists the DARs it needs in its `dars` key. See [Scenario file format](../scenario-format.md).

## Derived view

What the ledger model says each party should see at a step, worked out from the prepared transaction and declared fields only. `cdx matrix --derived` prints it, with cells such as `witness` and `non-witness`. See [`cdx matrix` reference](../cdx-matrix.md).

## Divulgence

Seeing a contract without being one of its stakeholders, because the party is informed of an ancestor exercise that created the contract. The contract is sent to the party in the transaction but is not in its active contract set. The vault example's `scenarios/divulgence.scenario.yaml` shows this case.

## dpm

The Daml Package Manager, the command-line tool that builds Daml packages and starts the local sandbox with `dpm sandbox`. `cdx` uses `dpm` 1.1.x, tested with 1.1.3. `CDX_DPM` can name the `dpm` program to use. See [Installation](../installation.md).

## Dry-run

A preview of one command that `cdx` prepares on a throwaway sandbox without committing it. `cdx dry-run` shows the interpreted transaction tree, the parties whose authority the root action needs, and a cost estimate. See [`cdx dry-run`](../cdx-dry-run.md).

## Fail closed

Refusing to proceed or returning a non-zero failure (such as inconclusive exit `6`, or refusing to start) whenever evidence is missing, ambiguous, or a security check cannot be verified, rather than silently passing. See [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md).

## Golden file

A committed copy of a normalized `cdx test` report (often called a *golden*) that a later run is compared with, byte for byte. `cdx test --golden PATH` reads the golden and never writes it; a difference is exit `1`. See [The golden compare](../cdx-test-exit-codes.md#the-golden-compare).

## Inconclusive

An outcome in which the evidence cannot decide whether an assertion passed or failed, for example because a read did not complete or the two views disagree. An inconclusive result fails the run with exit `6`, and there is no option to downgrade it.

## Informee

A party that the ledger informs of a transaction node, such as a create or an exercise. The informees of a node, together with those of its ancestors, are its witnesses. See [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md).

## Invariant

A promise about a whole scenario rather than one step. The one invariant in this release is `never`: a named party must not see a named template at any committed step. Reports name invariants by position, counting from 0: the first invariant in the list is `invariants[0].never`, and the second is `invariants[1].never`.

## Ledger end

The current offset at the tip of the local Canton sandbox ledger. `cdx` reads the ledger end before and after steps to bound the read interval (`meta.readInterval`) and to verify that a prepare call did not observe a moving ledger. See [`cdx test` exit codes and precedence](../cdx-test-exit-codes.md).

## MCP server

A server that speaks the Model Context Protocol, which lets an AI coding client call tools. `cdx mcp` is a read-only MCP server with five tools; it never writes a file, runs a program, or connects to a network. See [How to connect an MCP client](../how-to/mcp-client.md).

## Non-consuming choice

A choice declared `nonconsuming`, which leaves the contract it is exercised on active. A non-consuming exercise informs only the signatories, the actors, and the choice observers, not the contract observers. The vault example makes `Market.Borrow` non-consuming for this reason.

## Normalized report

The deterministic JSON report written by `cdx test --report`, with volatile ledger identifiers (such as party ids, contract ids, and timestamps) replaced by stable symbolic names so two runs can be compared byte for byte against a golden file. See [The golden compare](../cdx-test-exit-codes.md#the-golden-compare).

## Observed view

What each party's own read of the ledger held at a step. `cdx matrix` prints it by default, with cells `visible`, `not visible`, or `inconclusive (<reason>)`.

## Observer

A contract observer: a party named in a template's `observer` clause, which sees the contract without authorizing it. Naming a party in an ordinary field does not make it an observer.

## Participant

A Canton ledger node that hosts parties, interprets commands, and serves the Ledger API. In `cdx`, `dpm sandbox` runs a single local participant for the duration of one command.

## Party

An identity on the ledger that can sign, observe, or act on contracts. A scenario declares its parties in the `parties` key, and refers to one as `$Alice`. See [Scenario file format](../scenario-format.md).

## Prepared transaction

The interpreted transaction tree returned by Canton's prepare endpoint before submission or signing. `cdx` decodes it to compute the derived visibility view and to power `cdx dry-run`. See [Scenario file format](../scenario-format.md#the-derived-view-and-stepsderived).

## Reason code

A short code that `cdx` puts in a report or matrix to say why an assertion or cell has its outcome, for example `OBSERVED-PRESENT` when a party that must not see a template does see it. Reason codes come from `cdx`, unlike ledger error codes, which come from Canton or Daml. See [Troubleshooting](../troubleshooting.md).

## Root action

The top-level ledger command submitted by a scenario step—either a `create` or an `exercise`—as opposed to nested actions created inside an exercise's body. `expect.authorizers` checks the parties whose authority the root action requires. See [Scenario file format](../scenario-format.md#expect).

## Sandbox

A local Canton ledger started by `dpm sandbox` for one run. `cdx test`, `cdx matrix`, and `cdx dry-run` start a throwaway sandbox, use it, and stop it. It runs on Linux x86-64 and Linux ARM64. CI on native `linux/arm64` runners runs the Go tests, a smoke test of the release binary, and live sandbox checks. See [Installation](../installation.md#platform-compatibility).

## Scenario

A YAML file that tells `cdx` which parties exist, which creates and exercises to run in order, and what each party should and should not see. See [Scenario file format](../scenario-format.md).

## Selector

A typed reference in a scenario file to a contract created by an earlier step, written `$<step>.created[Module:Template]` (or with `#N` when a step creates multiple contracts of the same template). See [Scenario file format](../scenario-format.md).

## Signatory

A party that authorizes the creation of a contract and is needed to archive it. A signatory is always a stakeholder of the contract.

## Stakeholder

A signatory or a contract observer of a contract.

## Template

A Daml definition of a kind of contract, with its fields, signatories, observers, and choices. Scenarios name a template as `Module:Template`, for example `C01:ObservedNote`. See [Scenario file format](../scenario-format.md).

## Witness

An informee of a node, or of any ancestor of that node in the transaction. A `not_visible` or `never` assertion passes only when the template is absent from the party's complete read and the ledger model says the party is not a witness.

## Where to go next

- **Understand the rules behind these terms:** [How `cdx` decides visibility](../concepts/how-cdx-decides-visibility.md).
- **Find a command quickly:** the [cheat sheet](cheat-sheet.md).
