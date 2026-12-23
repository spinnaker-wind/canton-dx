# Corpus C-03: Nested Exercise to Child Create

Models `Parent` and `Child` on Daml SDK `3.7.4` (Daml-LF `2.3`, `--target=2.3`) to check witness closure (whether a party who saw the outer exercise also sees the nested create). A signatory authorizes creation and archival; a choice observer sees one exercise without becoming a stakeholder (a signatory or contract observer).
Status: the package builds and its Daml Script test passes with the pinned dpm 1.1.3 and SDK 3.7.4 (`dpm test`, run locally); CI runs `dpm build` and `dpm test` on it in the `corpus-test` step, and runs `cdx test --golden` on it twice in the `corpus-golden` step. The scenario file and its normalized golden are in this directory.

## Expected Observed Visibility

Daml Script checks Active Contract Set (`ACS`) presence only. Informee and witness closure checks (which parties the ledger records as seeing `SpawnChild` and its descendant `Child` create event) are checked by `cdx test` with the scenario file and golden in this directory, not in Script.

| Step | Event | `alice` (signatory/actor) | `bob` (choice observer) | `carol` (outsider) | Check status |
|---|---|---|---|---|---|
| 1 | Create `Parent` | Visible | Not visible | Not visible | ACS queried for all three parties in `C03Test` (after non-consuming `SpawnChild`); informees checked by the golden |
| 2 | `SpawnChild` + create `Child` | Informed (actor) / `Child` visible | Informed (`SpawnChild`), witness (`Child` create), not in `Child` ACS | Not informed / not visible | `Child` ACS queried for all three parties in `C03Test`; witness closure checked by `cdx test` and the golden, NOT tested in Script |

## Boundary and Negative Behavior

- **Unauthorized exercise:** `bob` submitting `SpawnChild` on `Parent` fails (`submitMustFail`). `bob` cannot see or control `Parent`.
- **No ACS promotion:** `bob` stays absent from `queryContractId bob parentCid` and `queryContractId bob childCid`.
