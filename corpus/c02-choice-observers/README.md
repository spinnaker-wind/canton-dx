# Corpus C-02: Consuming vs Non-Consuming Exercise with Choice Observer

Models `Watchable` on Daml SDK `3.7.4` (`--target=2.3`) to contrast consuming and non-consuming exercise visibility.
Status: the package builds and its Daml Script test passes with the pinned dpm 1.1.3 and SDK 3.7.4 (`dpm test`, run locally); CI runs `dpm build` and `dpm test` on it in the `corpus-test` step, and runs `cdx test --golden` on it twice in the `corpus-golden` step. The scenario file and its normalized golden are in this directory.

## Expected Observed Visibility

Daml Script checks Active Contract Set (`ACS`) presence only. Exercise informee visibility (which parties the ledger records as seeing the exercise) is checked by `cdx test` with the scenario file and golden in this directory, not in Script.

| Step | Event | `alice` (signatory/actor) | `bob` (contract observer) | `charlie` (choice observer) | `dave` (outsider) | Check status |
|---|---|---|---|---|---|---|
| 1 | Create `Watchable` | Visible | Visible | Not visible | Not visible | `C02Test` does not query ACS at create: it checks `bob` (visible) and `charlie` (not visible) after `Ping`, and all four parties only after `Close`. Informees checked by the golden. |
| 2 | `Ping` (non-consuming) | Informed | **Not informed** | Informed | Not informed | **Checked by `cdx test` and the golden; NOT tested in Script** |
| 3 | `Close` (consuming) | Informed | Informed | Informed | Not informed | Archival ACS absence tested in `C02Test`; informees checked by the golden |

## Boundary and Negative Behavior

- **Non-controller exercise:** `bob` cannot exercise `Ping` (`submitMustFail`).
- **No ACS promotion:** `charlie` stays absent from `queryContractId` after `Ping` and `Close`.
- **Post-archival exercise:** exercising `Ping` after `Close` fails (`submitMustFail`).
