# Corpus C-04: Fetch Inside a Choice by a Non-Stakeholder Actor

Models `Target` and `FetchGate` on Daml SDK `3.7.4` (`--target=2.3`) for fetch visibility.
Status: the package builds and its Daml Script test passes with the pinned dpm 1.1.3 and SDK 3.7.4 (run locally through `cdx test`); CI runs `dpm build` and `dpm test` on it in the `corpus-test` step, and runs `cdx test --golden` on it twice in the `corpus-golden` step. The scenario file and its normalized golden are in this directory.

## Expected Observed Visibility

Daml Script checks Active Contract Set (`ACS`) presence only. Fetch informee exclusion for `bob` (whether the ledger records `bob` as seeing the fetch) is checked by `cdx test` with the scenario file and golden in this directory, not in Script.

| Step | Event | `alice` (signatory) | `bob` (Target observer) | `charlie` (FetchGate actor) | `dave` (outsider) | Check status |
|---|---|---|---|---|---|---|
| 1 | Create `Target` | Visible | Visible | Not visible | Not visible | ACS tested in `C04Test`; informees checked by the golden |
| 2 | Create `FetchGate` | Visible | Not visible | Visible | Not visible | `C04Test` only queries `FetchGate` ACS for `bob` (not visible). `alice`, `charlie`, and `dave` are not queried. Informees checked by the golden. |
| 3 | `ReadTarget` + `fetch Target` | Informed | **Not informed** | Informed (actor witness) | Not informed | **Checked by `cdx test` and the golden; NOT tested in Script** |

## Boundary and Negative Behavior

- **Non-controller exercise:** `bob` cannot exercise `ReadTarget` on `FetchGate` (`submitMustFail`).
- **Missing disclosure:** `charlie` submitting `ReadTarget` without explicit disclosure fails (`submitMustFail`).
- **No ACS promotion:** `charlie` stays absent from `queryContractId charlie targetCid` after `ReadTarget`.
