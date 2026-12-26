# Conformance corpus

Small, self-contained Daml privacy scenarios in [`corpus/`](https://github.com/spinnaker-wind/canton-dx/tree/v0.2.0/corpus) that pin down specific Canton visibility rules. Each case has a Daml model, a Daml Script test, a `cdx` scenario file, and a normalized golden report.

Cases C-06 through C-08 are reserved in the numbering scheme and are not part of the current suite.

| Case | Summary |
|---|---|
| [C-01: Create with observers](c01-create-observers/README.md) | Signatory and contract observer see a created contract; an outsider does not. |
| [C-02: Choice observers](c02-choice-observers/README.md) | A contract observer is **not** informed of a non-consuming exercise, only of a consuming archival. |
| [C-03: Nested create](c03-nested-create/README.md) | A choice observer on the outer exercise also witnesses the create nested inside it (witness closure). |
| [C-04: Fetch visibility](c04-fetch-visibility/README.md) | A non-stakeholder actor can fetch a disclosed contract while the target's observer is not informed of the fetch. |
| [C-05: Divulgence and explicit disclosure](c05-divulgence/README.md) | Divulgence lets a party see a fetched contract, but acting on it later still requires explicit disclosure. |
| [C-09: Multiple actAs parties](c09-multi-actas/README.md) | Joint authority when a single step submits with more than one `actAs` party. |
| [C-10: Propose-accept workflow](c10-propose-accept/README.md) | Archival of a proposal and creation of a bilateral agreement stay invisible to an outsider. |
| [C-11: Mutation leak](c11-mutation/README.md) | Adding one party to an observer list flips their visibility from `not visible` to `visible` and fails `cdx test`. |
| [C-12: Reader rights](c12-any-party-reader/README.md) | Observer-rights guard: a reader with `CanReadAsAnyParty` is refused with `OBSERVER-RIGHTS` (exit `5`). |

To run any case, clone the repository and run `cdx test` from the repository root (see the [Quickstart](../docs/quickstart.md)).
