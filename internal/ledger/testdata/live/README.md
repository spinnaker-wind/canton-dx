# live ledger fixtures

These files are recorded by `TestLiveSandboxRunner` from a real
`dpm sandbox` (JSON Ledger API v2) when `CDX_E5_FIXTURE_DIR` points
here. The existing sdk job sets that path after sandbox-smoke and
sandbox-s4. They supplement the hand-written e1 fixtures in the
parent directory; they do not replace them.

Recorded names, when present:

| file | method and path |
| --- | --- |
| ledger-end.json | GET /v2/state/ledger-end |
| allocate-party.json | POST /v2/parties (first allocate) |
| submit-and-wait-for-transaction.json | POST /v2/commands/submit-and-wait-for-transaction (create) |
| submit-and-wait-for-transaction-exercise.json | POST /v2/commands/submit-and-wait-for-transaction (Archive) |
| update-by-id.json | POST /v2/updates/update-by-id (flat or transaction envelope) |
| update-by-id-oneof.json | POST /v2/updates/update-by-id (when the body uses the `update` oneof wrapper) |

Bodies are pretty-printed JSON. Request headers, including
Authorization, are not written. Recordings from CI are not
committed until they have been reviewed after a green run.
