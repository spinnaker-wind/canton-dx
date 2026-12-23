# Real Daml SDK 3.7.4 prepare fixtures (M3 S0)

- **Who this is for:** contributors working on the prepared-transaction decoder (M3 S5, #68) and on `cdx dry-run`.
- **What this is:** the exact requests and responses of one run of the S0 prepare spike (`tooling/spike/prepare_spike.py`, step `./ci.sh prepare-spike`) against a disposable, auth-off `dpm sandbox` (dpm 1.1.3, Daml SDK 3.7.4, JSON Ledger API `POST /v2/interactive-submission/prepare`). They are real server output, not hand-built.

## Files

| File | What it is |
|---|---|
| `<row>.request.json` | Exact request body sent for that matrix row |
| `<row>.response.json` | Exact response body received (HTTP 200 prepare responses, or the HTTP 400 error body) |
| `results.json` | The spike's per-row verdicts, as written by the run |
| `provenance.json` | Pins, the sandbox and spike commands, DAR sha256, party ids, synchronizer id, and the sha256 of every file above |
| `expected.json` | Hand-written oracle: expected values derived from the submitted commands and the Daml template, never from decoder output |

## Provenance and how the bytes were checked

- Captured by CI run 49176394370 (sdk job 151278796812) of PR #321 at 2026-12-13T23:42:55Z, from the bounded base64 log blocks, each block's byte count and sha256 checked on extraction.
- Every request, response and `results.json` here is byte-identical to the capture, and its sha256 equals the `files` entry in `provenance.json`. `tooling/spike/prepare_spike_test.py` re-checks this on every run.
- `provenance.json` differs from the captured file in exactly one field, `spikeCommand`. The run's script recorded the runner's temporary `--out` directory as an absolute path; the fixed script records it as `<out>` and shell-quotes the command (independent security review INFO-4). The committed file is what the fixed `provenance_command()` produces from the exact argument list of that run. The argument list was rebuilt from `ci.sh` and proved by re-joining it to the captured string. The captured file's sha256 was `76453ab709ad658896d82f3fb6555c59011c00607fdb1305fb8dd515062246f6`; the committed file's is `9917adf156180fe418ce55e391dbbe1baea3fc540a8d2ff1c85bc576ea9b2d91`. `provenance.json` is not listed in its own `files` map, so no other hash changes.
- Party ids, the synchronizer id, contract ids inside the prepared transactions, trace ids and `costEstimation` timestamps are specific to this run. Compare them through `provenance.json`, never as constants. `costEstimation` is volatile and must stay out of goldens (SPEC section 5 rule 4).

## Notes for the decoder

- `preparedTransaction` and `preparedTransactionHash` are standard base64. The hash is 32 bytes. `hashingDetails` is null because the spike does not set `verboseHashing`.
- The sandbox returned V2, V3 and V4 when each was requested, and V2 when none was requested. The decoder accepts V2 and V3 and must reject V4 (plan H-1). The V4 response is kept here as a real rejection input.
- The `interp-fail-contract-not-found` row is a preprocessing rejection of a malformed (non-suffixed) contract id (`COMMAND_PREPROCESSING_FAILED`). It is not a contract lookup failure.
