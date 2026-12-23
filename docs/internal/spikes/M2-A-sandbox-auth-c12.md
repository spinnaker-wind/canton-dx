# M2 Spike A: sandbox auth with per-party read-only tokens for C-12

- Status: Resolved (GO-WITH-ADAPTATION). The spike ran on 2026-12-12 (UTC); this note records the result in the repository.
- Issue: #284 (input to M2-X3).
- Pins: `dpm` 1.1.3, Daml SDK / Canton sandbox 3.7.4, JDK 21.

## Question

Can the ephemeral sandbox run with authentication enabled, with per-party
read-only users that hold only `CanReadAs` for their own party, so that C-12
(a reader with any-party rights is refused as an observer) can be tested
honestly? At the time of the spike the observer already provisioned
`CanReadAs` users and per-run tokens, but the sandbox ran without
authentication.

## What was tried

The sandbox was started with explicit ports and a generated HOCON file passed
with `-c`, enabling `ledger-api.auth-services` of type
`unsafe-jwt-hmac-256` with `target-audience = "cdx-spike-aud"` and
`max-token-life = "5m"`. The signing secret was referenced in that file only
as an environment placeholder (`${?...}`), never written as a literal, never
put on the command line, and not found afterwards in the config file or the
sandbox log. Reader users were created exactly as `observe.Provision` does
(`CreateUser(user, primaryParty)` plus `GrantReadAs`).

## Observed results (live, pinned SDK)

- Authentication is enforced: no token, a garbage token, a missing or wrong
  audience, an expired token, a token signed with the wrong secret and a
  token whose lifetime exceeds `max-token-life` all got 401; a correct admin
  token got 200.
- Per-party readers work: each reader's rights were exactly
  `[CanReadAs(party)]`. A reader could read its own party's filter (200) and
  could not submit (403).
- Confused-deputy reads were refused: Carol's reader querying Alice's filter,
  Bob's reader querying an Alice+Bob filter, any reader using
  `filtersForAnyParty`, and a reader creating a user all got 403.
  `update-by-id` of Alice's view as Carol's reader got 403.
- **C-12 is not refused by the ledger:** a reader holding
  `CanReadAsAnyParty` read Alice's filter and used `filtersForAnyParty`
  (200), and could list its own rights (`GET /v2/users/{id}/rights`, 200).
- `participant_admin` alone cannot submit or read party views (403); a
  separate acting user with `CanActAs` is needed for submission.

## Decision

GO-WITH-ADAPTATION. Because the participant lets a `CanReadAsAnyParty` user
read any party's view, C-12 cannot rely on the ledger rejecting the read.

**C-12 is enforced by `cdx`'s rights check.** After provisioning, and again
before every observation, `observe.Observer.CheckRights` lists each reader's
rights and refuses to observe unless they are exactly `CanReadAs` for the
reader's own party. The refusal is a policy outcome: exit 5
(`exitcode.PolicyDenied`) with reason `OBSERVER-RIGHTS`. This is recorded as
decision D-5 in
[docs/design/m2-test-runner-corpus.md](../design/m2-test-runner-corpus.md).

**Enabling sandbox authentication is deferred** to a separate follow-up issue
(the Spike A recipe: per-run secret and audience, an admin token for
management, a separate acting user). It changes the sandbox lifecycle that
M1 E4 proved, so it needs the owner's approval before it lands. SPEC section 4
allows this: only the enforcement claim depends on sandbox auth, and the
observed oracle holds without it.

## Where it landed on `main`

- PR #309, commit `3e710f6a3b80b304d01df1cc3c4e26158c22d926` ("feat(test):
  corpus C-05, C-09, C-11, C-12, CheckReport CI gate (#292 slice 3)"):
  the C-12 rights guard and the corpus case `corpus/c12-any-party-reader`.
  Run as is, every reader holds exactly `CanReadAs(party)` and the run passes
  (row C12-2, exit 0). Run with the corpus-only flag
  `--plant-any-party-reader Carol`, Carol's reader is granted
  `CanReadAsAnyParty` and `cdx` refuses with exit 5, `OBSERVER-RIGHTS`, and
  no report (row C12-1). Both runs are part of `./ci.sh corpus-golden`.
- The M2 score on `main` `774c91d53456df7ec2cc752b5ce51f10cc86d35c` graded
  M2-X3 PASS with this caveat recorded.
