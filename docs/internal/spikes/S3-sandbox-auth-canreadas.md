# S3: Sandbox authorization (HS256 JWT) and CanReadAs observation

- Status: Draft — pending a maintainer CI spike run
- Date: 2026-11-25
- Tags: auth, jwt, hs256, canreadas, observe, confused-deputy, spike
- **Who this is for:** Contributors and Continuous Integration (`CI`) maintainers. **You will need:** `dpm` `1.1.3`, Daml Software Development Kit (`SDK`) `3.7.4`, and CI script [ci.sh](../../../ci.sh).

This spike decides whether the disposable sandbox can enforce per-party read-only observation, which `internal/observe/` depends on. It is the highest CI priority because the **confused-deputy** corpus case must prove `cdx` cannot read with wider privileges than one party needs. Observation reads stay blocked until this design is confirmed on the pinned SDK.

Cites below to the shipped Canton 3.7.4 API use `canton-open-source-3.7.4-api.tar.gz` (sha256 `de0d5968dba1fec983979a63bd9fab2d970a46d44f813ddfecf91745e0dadc8e`). Behavior cites from `digital-asset/canton` `release-line-3.7` use `a027553cead0265a9cfaccd40f2691cb17ae5d32` (`VERSION` `3.7.5-SNAPSHOT`).

## Question

Can the `dpm` `1.1.3` sandbox with SDK `3.7.4` run with Ledger Application Programming Interface (`API`) authorization enabled via Human-Optimized Config Object Notation (`HOCON`) using per-run ephemeral Hash-based Message Authentication Code using SHA-256 (`HS256`) JSON Web Tokens (`JWT`), enforce one `CanReadAs(party)` user (a Ledger API user granted read-only rights for one party) per scenario party on `POST /v2/updates/get-updates-page` and `POST /v2/updates/update-by-id` with `TRANSACTION_SHAPE_LEDGER_EFFECTS`, and reject wider or invalid tokens?

## Hypothesis

Canton `sandbox` has no auth Command-Line Interface (`CLI`) flag (`digital-asset/canton@a027553cead0265a9cfaccd40f2691cb17ae5d32:community/app/src/main/scala/com/digitalasset/canton/cli/Cli.scala#L492-L547`). Authorization is HOCON via `-c <file>` or `-C key=value` (`Cli.scala#L171-L186`) under `canton.participants.sandbox.ledger-api.auth-services`. The HS256 testing type is `unsafe-jwt-hmac-256`, with optional `target-audience`, `target-scope`, and `max-token-life` (`community/app/src/pack/config/jwt/unsafe-hmac256.conf#L1-L8`; `community/base/src/main/scala/com/digitalasset/canton/config/AuthServiceConfig.scala#L58-L66`). Live `dpm sandbox` support remains `to verify`.

Per the maintainers' v0.1 design decisions, the per-run HMAC secret enters only via environment-variable substitution (`${?VAR}`) into a generated HOCON file (the file on disk holds the placeholder, never the secret literal; never on CLI arguments or in logs). Tokens set `aud` to an explicit per-run `target-audience`, set `sub` to the Ledger API user ID, use `exp` of at most 5 minutes, and set `max-token-life` to at most 5 minutes.

When `target-audience` and `target-scope` are unset, `sub` is required: the default audience-prefix and scope-format parsers set the Ledger API user ID from `sub` (`digital-asset/canton@a027553cead0265a9cfaccd40f2691cb17ae5d32:base/daml-jwt/src/main/scala/com/daml/jwt/AuthServiceJWTPayload.scala#L292` and `#L326`). Default tokens need either `aud` starting with `https://daml.com/jwt/aud/participant/` or `scope` containing `daml_ledger_api` (`#L95-L97`, `#L246-L338`); a token with only `sub` and `exp` is rejected (`#L335-L338`). Setting `target-audience` requires a matching `aud` (`community/base/src/main/scala/com/digitalasset/canton/auth/AuthServiceJWT.scala#L81-L85`). Those default and `target-audience` rules remain `to verify` live.

## Method

**Status: Draft — pending a maintainer CI spike run.** In CI ([ci.sh](../../../ci.sh)), start the `dpm` `1.1.3` sandbox with SDK `3.7.4` and a generated `-c` HOCON config enabling `unsafe-jwt-hmac-256` with an explicit `target-audience` and `max-token-life` of at most 5 minutes (`to verify`; per the maintainers' v0.1 design decisions). Supply the 256-bit random signing secret only through `${?VAR}` in that file. Mint short-lived JWTs (`exp` at most 5 minutes) with `sub` and the per-run `aud`. Using an admin token, allocate `Alice`, `Bob`, and `Carol`, then create one read-only user per party (`POST /v2/users`) holding only `CanReadAs(party)` (`POST /v2/users/{user-id}/rights` with `{ "userId": "...", "rights": [{ "kind": { "CanReadAs": { "value": { "party": "..." } } } }] }`, from shipped OpenAPI `GrantUserRightsRequest` `:4949-4972`, `Right` `:7478-7484`, `Kind` `:6480-6513`, and `CanReadAs` `:2832-2851`; live acceptance `to verify`), separate from the acting user.

The following command is `illustrative` and **pending CI** (not yet executed). The ready budget is 240 seconds, from [S4](S4-sandbox-backend.md). `dpm sandbox` wrapper flags remain `to verify`:

```sh
# illustrative — not yet executed; ready budget 240 s, from S4
# auth.conf sets canton.participants.sandbox.ledger-api.auth-services (unsafe-jwt-hmac-256)
# secret is referenced only as ${?VAR}; target-audience and max-token-life are set in the file
dpm sandbox -c "$AUTH_CONF" --canton-port-file "$PORTFILE" --ledger-api-port 18701 \
  --admin-api-port 18702 --json-api-port 18706  # plus the other S4 port flags
# wait until ledgerApi appears in $PORTFILE, fail if not ready in 240 s
```

Submit `Smoke:Note` (signatory `Alice`, observer `Bob`, non-stakeholder `Carol`) between `ledgerEnd` **offsets** (monotonic ledger position integers) `before` and `after` ([api.go](../../../internal/ledger/api.go)). Per the maintainers' v0.1 design decisions, observation reads use `POST /v2/updates/get-updates-page` (`openapi-3.7.4.yaml:1467-1481`) with `endOffsetInclusive` equal to the recorded `after` offset (`GetUpdatesPageRequest` `:4837-4896`, field `:4854-4862`) and repeat with `pageToken` (`:4881-4896`) until `nextPageToken` is empty (`JsGetUpdatesPageResponse` `:5820-5828`). Omitting `endOffsetInclusive` on an ascending paged query leaves `nextPageToken` populated for tailing (`:5824-5826`), so this spike does not use open-ended streams or `OffsetCheckpoint` items as its completeness signal. Use `transactionShape: "TRANSACTION_SHAPE_LEDGER_EFFECTS"`, `filtersByParty` set to that party alone, and `POST /v2/updates/update-by-id` corroboration. Never call the legacy JSON tree or flat update paths removed in `dpm` `1.1.2`, which `ci.sh` forbids ([ADR 0007](../adr/0007-sandbox-backend.md)).

## Test Matrix

| Case | Token / User | API Call | Expected Outcome (`to verify`) |
|---|---|---|---|
| No token | Missing `Authorization` | `GET /v2/state/ledger-end` | HTTP `401 UNAUTHENTICATED` |
| No `aud`, wrong `aud`, or expired | `aud` omitted, `aud` not the per-run `target-audience`, or `exp` past | `POST /v2/updates/get-updates-page` | HTTP `401` or `403` |
| Valid audience-scoped read | `CanReadAs(Bob)` user with matching `aud` | `POST /v2/updates/get-updates-page` `(before, after]` | Returns `Smoke:Note` event; pages until `nextPageToken` is empty; `update-by-id` agrees |
| Confused-deputy read | `CanReadAs(Carol)` user querying `Alice` filter | `POST /v2/updates/get-updates-page` | HTTP `403 PERMISSION_DENIED` |
| Non-witness completeness | `CanReadAs(Carol)` user querying `Carol` filter | `POST /v2/updates/get-updates-page` with `endOffsetInclusive = after` | Zero `Smoke:Note` events; paging ends with an empty `nextPageToken` |

## Pass / Fail Criteria & Fallbacks

- **Pass:** Unauthenticated, missing-`aud`, wrong-`aud`, and expired tokens fail (`401`/`403`); a valid audience-scoped token succeeds; `CanReadAs(Carol)` cannot query `Alice`'s filter (`403`); and `POST /v2/updates/get-updates-page` pages until `nextPageToken` is empty with `TRANSACTION_SHAPE_LEDGER_EFFECTS` witness filtering intact.
- **Fallback 1 (`jwt-jwks`):** If `unsafe-jwt-hmac-256` is unsupported on the `dpm` `1.1.3` sandbox with SDK `3.7.4`, test ephemeral local JSON Web Key Set (`JWKS`) `RS256` verification served on `127.0.0.1` using `type = jwt-jwks` (`community/app/src/pack/config/jwt/jwks.conf#L4`; `AuthServiceConfig.scala#L242-L249`). The name `jwt-rs-256-jwks` was not found in the `release-line-3.7` config readers at this commit (`community/app-base/src/main/scala/com/digitalasset/canton/config/CantonConfig.scala#L1081-L1096`). `type = jwt-rs-256-crt` with `certificate = <file>` is an alternative (`community/app/src/pack/config/jwt/certificate.conf#L8`; `to verify` live).
- **Fallback 2:** If sandbox auth cannot be enabled, drop **only** the confused-deputy enforcement claim and its corpus case for Tier 2 (`T2`), and state that limit in docs and reports. **The observed oracle** (the participant's ground-truth per-party projection) **still holds** because the participant applies party filters server-side. The constraint is that reports must not claim confused-deputy enforcement when the sandbox could not reject a wider token.
- **Maintainer intake dependencies:** None; `HS256` (`crypto/hmac`) and `RS256` (`crypto/rsa`) use the Go standard library only.

## Open CI Checks

- [ ] Verify `-c` HOCON `unsafe-jwt-hmac-256` with env-var secret substitution, explicit `target-audience`, `max-token-life`, and the four token cases on `dpm` `1.1.3` / SDK `3.7.4` (`to verify`) (**pending CI**).
- [ ] Verify `POST /v2/users`, the `CanReadAs` rights payload, and `POST /v2/updates/get-updates-page` paging until `nextPageToken` is empty (`to verify`) (**pending CI**).
- [ ] Execute all five matrix cases in the CI `sdk` job (**pending CI**).
- [ ] Record final auth verdict or fallback decision in this file (**pending CI**).
