# Corpus C-10: Propose-Accept Workflow

Models `Proposal` and `Agreement` using the `Propose-Accept (Daml)` pattern on Daml SDK `3.7.4` (Daml-LF `2.3`, `--target=2.3`). A signatory authorizes creation and archival; a contract observer sees both without authorizing.
Status: the package builds and its Daml Script test passes with the pinned dpm 1.1.3 and SDK 3.7.4 (`dpm test`, run locally); CI runs `dpm build` and `dpm test` on it in the `corpus-test` step, and runs `cdx test --golden` on it twice in the `corpus-golden` step. The scenario file and its normalized golden are in this directory.

## Expected Observed Visibility

Daml Script checks Active Contract Set (`ACS`) presence only. Informee checks (which parties the ledger records as seeing an event) on `Accept` archival and resulting creation are checked by `cdx test` with the scenario file and golden in this directory, not in Script.

| Step | Event | `alice` (proposer) | `bob` (accepter) | `carol` (outsider) | Check status |
|---|---|---|---|---|---|
| 1 | Create `Proposal` | Visible | Visible | Not visible | `Proposal` ACS queried for all three parties in `C10Test`; informees checked by the golden |
| 2 | `Accept` (archives `Proposal`, creates `Agreement`) | Informed / `Proposal` absent, `Agreement` visible | Informed / `Proposal` absent, `Agreement` visible | Not informed / not visible | Post-`Accept` `Proposal` absence (`alice`, `bob`) and `Agreement` ACS (all three parties) queried in `C10Test`; exercise informees checked by the golden |

## Boundary and Negative Behavior

- **Unilateral agreement:** `alice` cannot create `Agreement` without `bob` exercising `Accept` (`submitMustFail`).
- **Non-controller accept:** `alice` cannot exercise `Accept` on `Proposal` (`submitMustFail`).
