# internal/prepared: PreparedTransaction decoder (issue #68)

**Who this is for:** maintainers who change the vendored protos or the generated bindings.

`internal/prepared` decodes the `preparedTransaction` from a Canton 3.7.4 JSON Ledger API prepare response into a validated node tree. The decoder **fails closed**: any unknown field, unknown enum value, unsupported hashing scheme, broken reference or cap overflow returns an error, never a partial tree. Output always says **"decoded, hash not verified"**, because `cdx` v0.1.0 does not verify `preparedTransactionHash`.

## Layout

| Path | What it is |
|---|---|
| `proto/` | The vendored proto subset. Three files are verbatim from `canton-open-source-3.7.4-api.tar.gz`. `prepared_transaction_subset.proto` is derived: byte-identical extracts of four blocks of `interactive_submission_service.proto`. |
| `proto/MANIFEST` | Upstream repo, tag and commit, tarball URL and sha256, a sha256 per file and a sha256 per extracted block. `vendor_test.go` checks it. |
| `buf.yaml`, `buf.gen.yaml` | Local-only buf configuration: no dependencies, no registry, only the local `protoc-gen-go` plugin. Managed mode sets `go_package`, because the upstream protos set none. |
| `pb/` | The generated Go bindings, checked in exactly as CI produced them. Never edit them by hand. |
| `decode.go` | The decoder (`Decode`, `DecodeBase64`, `ParseHashingScheme`, `Render`). |
| `testdata/real/sdk-3.7.4/` | Real Canton 3.7.4 sandbox prepare fixtures captured by the M3 S0 CI spike (run 49176394370): request and response pairs for single and multi `actAs`, the V2, V3, V4 and default schemes, and two interpretation failures, plus `provenance.json`, `results.json` and `expected.json`. `real_test.go` decodes them; the folder README gives the provenance. |

## Limits (constants in decode.go)

| Limit | Value | Why |
|---|---|---|
| `MaxEncodedLen` | 1 MiB of base64 text | Same as the JSON Ledger API client's response cap. Oversize input gives "prepared transaction too large". |
| `RecursionLimit` | 100 | Protobuf message nesting during decoding. |
| `MaxNodes` / `MaxRoots` / `MaxChildren` | 10000 / 1000 / 1000 | Bounds on the flat node table, which the recursion limit does not cover. |
| `MaxDepth` | 100 | Depth of the node tree walk. |

Accepted hashing schemes: V2 and V3 only. Accepted transaction and node LF versions: `2.1`, `2.2`.

## Regenerating pb/

You do not run buf locally. `./ci.sh proto-gen` in the CI `go` job does all of it:

1. Checks that the buf config passes the static gate.
2. Downloads the pinned buf (`tooling/versions.env`, sha256-checked) and builds `protoc-gen-go` from the `go.sum`-pinned `google.golang.org/protobuf`.
3. Runs `buf generate` inside a digest-pinned `ubuntu:24.04` container with `--network none`. It first proves the container has no network and that the probe can detect a network.
4. Compares the result byte for byte with `pb/`.

If you change a vendored proto or the buf config, CI fails and prints the regenerated files as `CDX-PROTOGEN-FILE` base64 blocks, each with its sha256. Check the sha256 of each block, then commit the decoded files under `pb/` unchanged in a follow-up commit. The next CI run must pass the comparison.
