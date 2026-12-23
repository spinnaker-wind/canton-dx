# ledger testdata

These JSON fixtures are hand-written from the published JSON Ledger API v2
OpenAPI / docs (Digital Asset, 3.x). They stay as the unit-test oracle
for the parser (e1). The e5 hook in the existing sdk job records live
responses from a real `dpm sandbox` into `testdata/live/` as a
supplement; it does not overwrite the files in this directory. Live
recordings are written only when `CDX_E5_FIXTURE_DIR` is set (the sdk
job sets it to `testdata/live`). They are not committed until reviewed
after a green run.

| file | method and path | source |
| --- | --- | --- |
| ledger-end.json | GET /v2/state/ledger-end | docs/OpenAPI: `offset` is an int64 JSON number; 0 is valid on an empty ledger |
| allocate-party.json | POST /v2/parties | docs/OpenAPI: `partyDetails.party` |
| submit-and-wait-for-transaction.json | POST /v2/commands/submit-and-wait-for-transaction | docs: `transaction` envelope with `updateId` and `events` |
| update-by-id.json | POST /v2/updates/update-by-id | docs: same `transaction` envelope (one accepted shape) |
| update-by-id-oneof.json | POST /v2/updates/update-by-id | docs/OpenAPI: `update` oneof wrapper `Transaction.value` |
| create-user.json | POST /v2/users | OpenAPI `CreateUserResponse`: the created `user` with `id` and `primaryParty` |
| grant-user-rights.json | POST /v2/users/{user-id}/rights | OpenAPI `GrantUserRightsResponse`: `newlyGrantedRights` holding one `CanReadAs` right in the `kind` oneof shape |
| get-updates-page.json | POST /v2/updates/get-updates-page | OpenAPI `JsGetUpdatesPageResponse`: two `update` oneof entries (`Transaction`, `OffsetCheckpoint`), both page offsets, and a non-empty `nextPageToken` (another page follows) |
| get-updates-page-last.json | POST /v2/updates/get-updates-page | OpenAPI `JsGetUpdatesPageResponse`: an empty last page; `nextPageToken` is absent, which ends a read |
| prepare-submission-request.json | POST /v2/interactive-submission/prepare (request) | OpenAPI `JsPrepareSubmissionRequest`, with every optional field set: the exact compact body `PrepareSubmission` must produce for `goldenPrepareRequest()` in `prepare_test.go`, key order included |
| prepare-submission-response.json | POST /v2/interactive-submission/prepare (200) | OpenAPI `JsPrepareSubmissionResponse`: a short fake `preparedTransaction` (base64 of text and four bytes), a 32-byte `preparedTransactionHash` (bytes 0 to 31), scheme V2, `hashingDetails` null and a `costEstimation` object. Shape derived from the S0 real capture; no party, contract, trace or synchronizer id from it |
| prepare-submission-response-v4.json | POST /v2/interactive-submission/prepare (200) | The same body with `HASHING_SCHEME_VERSION_V4`. A real 3.7.4 participant answers V4 when V4 is requested; the client refuses any scheme other than the V2 it asked for |
| prepare-submission-error.json | POST /v2/interactive-submission/prepare (400) | The error body shape of the S0 capture (`code`, `cause`, `traceId`, `context`, ...) with `DAML_AUTHORIZATION_ERROR`. The `cause` text is made-up and must never reach an error string |
| fuzz/FuzzCheckBearerToken/*, fuzz/FuzzCheckUserID/*, fuzz/FuzzRedactErrorChain/* | (none) | Seed corpora for the Y-L8 fuzz targets in `fuzz_test.go`, in Go's `go test fuzz v1` format. They run inside plain `go test`. File names say what each seed is (`valid-*`, `bad-*`, `short-*`, `regress-*`). `regress-digit-token-control-noise` is the one input the fuzzer found: a single-digit token and a control byte in the text |

The prepare fixtures were written by hand, not recorded. They use made-up
ids (`Alice::1220aaaa`, `synchronizer-1::1220cccc`) and no value from the
S0 captures except the response field names and the V2/V4 behaviour. To
change one, edit it here and keep `prepare_test.go` in step; there is no
generator. The real 3.7.4 captures live in
`internal/prepared/testdata/real/sdk-3.7.4/`.

The two fixtures added for users and rights follow the Canton 3.7.4 JSON
Ledger API OpenAPI shapes. They were written by hand, not recorded, and
nothing in them is a real party, user, token, or transaction. To change
one, edit the JSON here and keep the matching test in `users_test.go` in
step; there is no generator.

The two fixtures added for paged updates follow the Canton 3.7.4 JSON
Ledger API OpenAPI shapes. They were written by hand, not recorded, and
nothing in them is a real party, token, or transaction. To change one,
edit the JSON here and keep the matching test in `updates_page_test.go`
in step; there is no generator.

The parser accepts a flat `updateId`, a `transaction` wrapper, and the
`update` oneof wrapper. Unknown JSON fields are ignored and duplicate
keys follow encoding/json last-wins; both are left as-is.
