# Local dependency check (depcheck)

This is the free, fail-closed replacement for GitHub's dependency-review
API on this repository. Spinnaker Wind declined paid GitHub
Code Security (2026-11-24). The marketplace `dependency-review` Actions
job was removed after this check ran green on pull requests #7, #8
and #9.

## For a beginner

A Go project lists its third-party libraries in two text files at the
repo root:

- `go.mod` says *which* module paths and versions the project requires
  (and any `replace` / `exclude` / `retract` directives).
- `go.sum` records cryptographic checksums for those modules (and for
  their own go.mod files) so a later download can be checked.

A *licence* (SPDX id such as `Apache-2.0` or `MIT`) is the legal terms
under which we may use a module. A *vulnerability* is a published
security defect in a specific module version. `govulncheck` is a Google
tool, already pinned in `tooling/versions.env` and already run in the
`go` CI job, that compares the modules we actually import against a
known-vulnerability database.

This check looks at a pull request and asks two questions:

1. Did `go.mod` or `go.sum` *add or change* any module version compared
   with the pull request's base commit? If yes, every such version must
   already appear in `tooling/deps-policy.txt` **as that file exists on
   the PR base commit** (usually `main`), with a permitted licence and
   a reviewer name and date. If the file is missing, unreadable, or
   malformed, or a licence is unknown or not permitted, the check
   **fails**. That is "fail-closed": we do not guess, and we do not
   pass on incomplete data. A new dependency therefore needs its
   policy row to land on main *before* the PR that introduces the
   module.
2. Regardless of whether any dependency changed, run the same pinned
   `govulncheck` as the `go` job. A known vulnerability is a failure.

If a pull request does not touch `go.mod` or `go.sum`, question 1
passes immediately (there is nothing new to allow) and question 2
still runs.

## How to add a third-party module

1. Confirm there is no stdlib alternative, and that the licence is
   `Apache-2.0`, `MIT`, `BSD-2-Clause`, `BSD-3-Clause`, `ISC`, or
   (only after a human has read the terms, and only as an exact
   version, unmodified and not vendored) `MPL-2.0`.
2. Open a pull request that adds *only* a reviewed row to
   `tooling/deps-policy.txt` (see the file header for the exact field
   format) with your name and the review date. After independent security review
   it is pushed to main.
3. In a follow-up pull request, add the `require` (and the resulting
   `go.sum` lines). The depcheck job will read the allowlist from
   main (the PR base) and accept the module.
4. Do not add a new Actions marketplace tool or a new Go import just
   to make the checker work.

A pseudo-version, a pre-release (`v1.2.3-rc1`) or a
`+incompatible` / `+build` version cannot be covered by a range row;
give it its own exact-version row. Range rows match only release
versions of the form `vX.Y.Z`.

## go.sum and `/go.mod` checksum lines

`go.sum` records two lines per module version: one for the module
zip and one for that version's own go.mod file, written as
`path version/go.mod h1:…`. This checker folds both lines under the
same `(path, version)` key.

- Completing the complementary `/go.mod` hash for a version that is
  already on the base side is not a new dependency and does not need
  a new policy row.
- A *new* module version that appears in go.sum, even if it appears
  only as a `version/go.mod` line and even if it is not listed in
  `go.mod` `require` (an indirect or incomplete sum entry), **does**
  need a policy row. That is fail-closed and will be noisy once the
  tree has a real dependency graph: every newly introduced
  transitive version must be reviewed and listed on main first.
- Replacing an existing hash line is always a failure (checksum
  mutation).

## What the program does (design)

`tooling/depcheck.py` is standard-library Python 3. It does not
install packages and does not talk to the network. It:

- reads two sides of a diff, either as files (`--base-mod`,
  `--head-mod`, and the matching `--base-sum` / `--head-sum`) or
  from git (`--base` and `--head` SHAs plus `--root`);
- in git mode, always loads `tooling/deps-policy.txt` from the *base*
  commit (`git show BASE:tooling/deps-policy.txt`). A policy file on
  the head commit or in the work tree is ignored;
- parses `go.mod` require and replace directives and every `go.sum`
  `module version` key;
- treats as a *change* any module version present on the head side
  and not the base, and any existing module version whose `go.sum`
  checksum set changed (checksum mutation is a failure);
- treats a `go.sum`-only addition of the complementary
  `version/go.mod` checksum for a version already on the base side
  as completing the sum file, not as a new module;
- treats a `go.sum`-only introduction of a *new* module version as a
  new dependency that must be in the policy (fail-closed);
- treats a new local-path `replace` (`=> ./foo`, `../foo`, or an
  absolute path) as a failure unless the replaced module has a
  `local-replace-reviewed` policy row on the base allowlist;
- fails if two policy rows cover the same module version (or the
  same local replace) and disagree on SPDX;
- requires every changed module version to match a policy row
  (exact version, or a `vX.Y.Z:vA.B.C` inclusive *release-only*
  range) whose SPDX licence is in the permissive set;
- for MPL-2.0: allows and flags only an exact-version row, and only
  when the head tree does not contain `vendor/<module>` and no
  `replace` names the module. A range row with MPL-2.0 is a parse
  error. The flag is printed on both stdout and stderr as
  `MPL-2.0 REVIEW FLAG:` so it is visible in the CI log.

`ci.sh depcheck` extracts `tooling/depcheck.py` from `DEPCHECK_BASE`
into a temporary directory and runs that copy (not the copy in the
PR head checkout), then runs `step_vuln` unchanged (same `GOBIN`,
same `GOVULNCHECK_VERSION`, same module hash check, same
`govulncheck ./...`). No new tool is introduced.

The GitHub Actions job `depcheck` is a `pull_request` job with
job-level `permissions: contents: read`, `persist-credentials: false`,
and no `secrets.*`. It reuses the already-pinned
`actions/checkout` SHA and `ci.sh go-install` / `go-assert`. The
marketplace `dependency-review` job is no longer in the workflow.

A missing base or head *commit* (wrong SHA, or a shallow clone that
did not fetch the object) is reported as "is not in this repository
(need fetch-depth: 0, or the SHA is wrong)", not as "has no go.mod".
"has no go.mod" is reserved for a commit that exists but lacks that
file.

## What this check's safety relies on

Reading the checker and the allowlist from the PR base stops a
same-PR self-approval: editing `tooling/depcheck.py` or
`tooling/deps-policy.txt` on the branch does not change the tool
that judges the PR, and a new dependency cannot be approved in the
same change that introduces it.

That is not the only gate. The live `protected-paths` ruleset
(`ci.sh`, `tooling/*`, `tooling/**/*`, `.github/**/*`, and the
other listed globs) stops a same-repo `b/*` push from the sprint lane from
weakening the workflow or the checker. Main is not merged via pull
request; a change reaches main only after the independent security reviewer's diff review
and `push.sh`. Those two controls are what the safety of this check
rests on.

A fork pull request is not subject to the push ruleset. A fork
could still edit `.github/workflows/ci.yml` (or `ci.sh`) in a way
that skips the base extract. The workflow trigger is
`pull_request` with a read-only token and no secrets, so that is
not a secret-exfiltration path, but the depcheck *job* would no
longer be trustworthy for that PR. Independent security review of the diff,
and `allow_forking` being a separately tracked repo setting, remain
the controls for that case.

## Protected paths

New and changed files in this slice live under `.github/**/*`,
`tooling/*` / `tooling/**/*`, and `ci.sh`. All of those globs are on
the live `protected-paths` ruleset, so a `b/*` branch cannot weaken
the check.

## Exit codes

- 0: policy passed (and, when invoked via `ci.sh depcheck`,
  govulncheck also passed). An MPL-2.0 REVIEW FLAG may still be
  printed on a passing run.
- 1: a finding (new module not in policy, disallowed licence,
  checksum mutation, disagreeing policy rows, unreviewed local
  replace, vendored or replaced MPL-2.0, govulncheck hit, or a
  usage error on required inputs).
- The program prints every finding to stderr and a one-line
  summary (plus any MPL flags) to stdout. It never prints secrets.

## Routines and variables (every name)

This section is a map of every function, class, and module-level name in
`tooling/depcheck.py`, for readers who have not worked on the file.

### Module-level constants

- `LICENCE_PERMISSIVE`: the SPDX identifiers a policy row may use without
  a special flag (`Apache-2.0`, `MIT`, `BSD-2-Clause`, `BSD-3-Clause`,
  `ISC`).
- `LICENCE_FLAGGED_REVIEW`: SPDX identifiers that may appear on an
  exact-version reviewed row and are then flagged (`MPL-2.0`).
- `LOCAL_REPLACE_SPEC`: the version-spec token
  `local-replace-reviewed` required for a new local-path replace.
- `_RELEASE_RE`: regular expression for a release `vX.Y.Z` only (no
  pre-release, no `+build` / `+incompatible`). Range endpoints and
  range candidates must match this.
- `_MODULE_RE`: conservative regular expression for a Go module path
  (fail-closed: a path that does not match is a parse error).
- `_DATE_RE`: `YYYY-MM-DD` shape; calendar validity is checked separately.
- `_MAX_FIELD`: 256-character cap on any single policy field or version
  token, so a huge paste cannot balloon logs.
- `_GIT_SHOW_PATHS`: the only paths `git show` may fetch (`go.mod`,
  `go.sum`, `tooling/deps-policy.txt`).

### Errors and data types

- `DepcheckError`: one fail-closed finding whose message is already safe
  to print (no secrets, printable text).
- `Replace`: one go.mod replace (`old_path`, `old_ver`, `new_path`,
  `new_ver`, `is_local`). `local_key` identifies a local replace for
  the base-vs-head diff.
- `GoMod`: parsed go.mod (`versions` for requires and remote replace
  targets, `replaces` for every replace directive).
- `PolicyRow`: one validated allowlist row (`module`, `version_spec`,
  `spdx`, `reviewed_by`, `reviewed_date`, `lineno`). `is_range` and
  `is_local_replace` are derived from `version_spec`.
- `CheckResult`: outcome of a comparison (`findings`, `flags`, `added`).
  `ok` is true only when `findings` is empty.

### Parsers

- `_strip_gomod_comment`: drops a `//` comment from a go.mod line.
- `parse_gomod`: walks a go.mod into a `GoMod`. Unknown or unclosed
  syntax is a `DepcheckError`. `exclude` / `retract` / `tool` blocks
  are skipped.
- `_parse_gomod_directive`, `_parse_require_spec`, `_parse_replace_spec`,
  `_add_mod`: helpers for a single require or replace line. A local
  replace is recorded on `GoMod.replaces` only; a module replace
  target must have a version and is added to `versions`.
- `parse_gosum`: walks a go.sum and returns
  `{(path, version): {hash-line, ...}}`. The `/go.mod` suffix is folded
  into the same key so completing a sum is visible as a superset, and a
  replaced hash is visible as a mutation. A version that appears only
  as `/go.mod` is still in play.
- `parse_policy`: walks the allowlist. Every non-comment line must have
  exactly five `|` fields; licence, date, and module path are validated.
  A disallowed licence in the file itself is a parse error. An
  MPL-2.0 range or `local-replace-reviewed` row is a parse error.
- `_reject_disagreeing_overlaps` and `_rows_overlap`: fail the policy
  parse when two rows cover the same module version (or the same local
  replace) with different SPDX licences.

### Policy matching

- `_valid_date`: true only for a real Gregorian `YYYY-MM-DD`.
- `_valid_version_spec`: true for an exact version token, a
  release-only `vX.Y.Z:vA.B.C` range, or `local-replace-reviewed`.
- `_semver_tuple`: turns a release `vX.Y.Z` into a comparable tuple, or
  `None` otherwise.
- `version_matches_spec`: exact equality, or inclusive range when the
  candidate *and* both ends are release versions. Pseudo-versions,
  pre-releases and `+incompatible` never match a range.
- `find_policy_rows`: every covering row for a `(module, version)`.
- `find_local_replace_row`: the `local-replace-reviewed` row for a
  module, or `None`.

### Diff and decision

- `in_play_versions`: union of require versions, remote replace
  targets, and go.sum `(path, version)` keys on one side of the diff.
- `checksum_mutations`: existing go.sum keys whose recorded hash set is
  not a subset of the head set (a replaced or dropped hash). Adding the
  complementary `/go.mod` line is not a mutation.
- `module_is_vendored`: true when `vendor/<module>` or
  `vendor/<module>/...` appears in the head path list;
  `vendor/<module>-extra` does not match.
- `check_policy`: parse both sides and the policy; record mutations,
  any head-only module version that has no covering row, disagreeing
  licences, new unreviewed local replaces, and MPL-2.0 vendor/replace
  violations; flag an allowed exact MPL-2.0 row. Parse errors become
  findings (fail-closed).
- `_apply_mpl_constraints`: the MPL-2.0 vendor / replace / flag rule
  for one module version.

### Git, files, and the command line

- `_git_commit_exists` / `_require_commit`: a SHA must be 40–64 hex
  characters *and* name a commit object in the repository. A missing
  object is reported clearly (not as "has no go.mod").
- `_git_show`: `git show SHA:path` for a path in `_GIT_SHOW_PATHS`. A
  missing file is `None` (valid for `go.sum` on a stdlib-only tree);
  any other git error is a failure.
- `_git_vendor_paths`: `git ls-tree -r --name-only SHA -- vendor`.
- `extract_base_tool`: writes `BASE:tooling/depcheck.py` to a
  destination path; used by tests. `ci.sh depcheck` does the same
  extract with `git show` before invoking Python.
- `_read_file`: UTF-8 file read; `missing_ok` returns an empty string
  for an absent `go.sum`.
- `run_from_git`: load inputs from two commits, the policy from the
  *base* commit, and vendor paths from the head commit, then call
  `check_policy`. A missing `go.mod` or missing base policy file is a
  failure.
- `run_from_files`: load both sides from paths (used by unit tests).
- `_format_report`: one-line stdout summary, any `MPL-2.0 REVIEW FLAG`
  lines on stdout *and* in the stderr body, plus findings.
- `main`: argparse entry point. Either `--base/--head` (git; policy
  always from the base commit; `--policy` is ignored) or
  `--base-mod/--head-mod` (files; `--policy` required, optional
  `--vendor-path`). Exit `0` on pass, `1` on any finding or usage
  error.

### `ci.sh` and the workflow

- `step_depcheck`: requires `DEPCHECK_BASE` and `DEPCHECK_HEAD` as full
  40-character commit SHAs present in the repository, extracts
  `tooling/depcheck.py` from the base into a temporary directory, runs
  that copy, then calls `step_vuln` unchanged (`GOVULNCHECK_VERSION`,
  `GOVULNCHECK_MODULE_H1`, `GOBIN="$TOOLS_DIR/bin" go install ...`,
  sumdb hash check, `govulncheck ./...`).
- The `depcheck` GitHub Actions job is `pull_request`-only, with
  job-level `permissions: contents: read`, `persist-credentials: false`,
  `fetch-depth: 0`, and no `secrets.*`. It reuses the existing
  `actions/checkout` SHA and `ci.sh go-install` / `go-assert`.
