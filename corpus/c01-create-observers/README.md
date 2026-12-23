# Corpus C-01: Create with Observers

Models creation visibility for `ObservedNote` on Daml SDK `3.7.4` (`--target=2.3`).
Status: the package builds and its Daml Script test passes with the pinned dpm 1.1.3 and SDK 3.7.4 (`dpm test`, run locally); CI runs `dpm build` and `dpm test` on it in the `corpus-test` step, and runs `cdx test --golden` on it twice in the `corpus-golden` step. The scenario file and its normalized golden are in this directory.

## Expected Observed Visibility

Daml Script checks final Active Contract Set (`ACS`) visibility only. Informee checks (which parties the ledger records as seeing an event) are checked by `cdx test` with the scenario file and golden in this directory, not in Script.

| Step | Event | `alice` (signatory) | `bob` (contract observer) | `carol` (outsider) | Check status |
|---|---|---|---|---|---|
| 1 | Create `ObservedNote` | Visible (informee) | Visible (informee) | Not visible | ACS tested in `C01Test`; informees checked by the golden |

## Boundary and Negative Behavior

- **Unauthorized create:** `bob` submitting `createCmd` fails (`submitMustFail`), because observers lack creation authority.
- **Non-stakeholder isolation:** `carol` gets `None` from `queryContractId` and `[]` from `query @C01.ObservedNote`.
