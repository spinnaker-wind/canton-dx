# Contributing to canton-dx

canton-dx is licensed under Apache-2.0. There is no CLA. Instead, every commit
must carry a Developer Certificate of Origin (DCO) sign-off.

The repository is <https://github.com/spinnaker-wind/canton-dx>. Report a bug
or suggest a change in the [issue tracker](https://github.com/spinnaker-wind/canton-dx/issues),
and propose a change as a [pull request](https://github.com/spinnaker-wind/canton-dx/pulls)
against `main`. Opening an issue or a pull request needs a GitHub account.
Report security problems privately, as described in [Security policy](SECURITY.md).

## Build and test setup

To build `cdx` from source and run the local Go verification suite, install the pinned Go 1.27.5 toolchain following [Installation — Build from source](docs/installation.md#build-from-source), then run:

```sh illustrative
./ci.sh all-go
```

To also run scenario and corpus checks locally, follow steps 3–5 of [Installation](docs/installation.md) to install JDK 21, dpm 1.1.3, and Daml SDK 3.7.4.

## Sign-off

Add a `Signed-off-by` trailer with `git commit -s`. It appends a line like this, whose email must match the commit author:

```text
Signed-off-by: Your Name <you@example.com>
```

CI (`./ci.sh dco`) rejects any commit without a matching sign-off. It also
rejects `Co-authored-by` trailers; list only the human author who signs off.

## Checks

Run `./ci.sh all-go` before opening a pull request. New direct Go
dependencies must be Apache-2.0, MIT, BSD, or ISC licensed (no AGPL) and need
review before they are added.

## Code blocks in documentation

Automated documentation checks (`go test ./internal/docscheck/...`) read
every user-facing Markdown page: this page (`CONTRIBUTING.md`), `README.md`,
and the pages under `docs/` and `examples/`, except design notes,
architecture decision records (ADRs), spike reports, and
`docs/quickstart.md`, which `quickstart-verify` runs as written. On those
pages:

- every fenced code block names its language, one of `sh`, `text`,
  `json`, `yaml`, or `go` (write `sh`, not `bash` or `console`);
- every `sh` block is either run by a harness test, listed in
  `snippetRuns` in `internal/docscheck/snippets_test.go`, or tagged
  illustrative: write `sh illustrative` after the opening fence (prefer
  the fence tag over a comment line inside the block so copyable code
  stays clean);
- `snippetRuns` records the exact body of every run block, so adding,
  removing, or changing a line of a run block fails until its entry (and
  the test that runs it) is updated in the same change;
- `json` and `yaml` blocks must parse, and `go` blocks must parse and be
  gofmt-formatted, whether or not they are tagged illustrative;
- a `text` block that shows the output of a `cdx` command listed in
  `cdxCases` in `internal/docscheck/docscheck_test.go` must match the real
  output of that command; other `text` blocks are not compared with any
  output.

## Other documentation checks

The same package checks every tracked Markdown page, design notes and
ADRs included:

- links: every relative link, image, and reference definition must point
  at a file or directory inside the repository, and every `#anchor` at a
  heading of the target page, spelled as GitHub spells it (lower case,
  punctuation removed, spaces as `-`, `-1`, `-2` for repeated headings);
  see `internal/docscheck/links_test.go`.
- commands, flags, and keys: on the user-facing pages and
  `docs/quickstart.md`, every `cdx <command>` and `--flag` in an inline
  code span or an `sh` block must exist in `cdx help` (or be a spelling
  from the dispatch table in `cmd/cdx/main.go`, such as `--version`), and
  every key of a scenario in a `yaml` block, or of a report or policy
  file in a `json` block, must exist in its schema under `schemas/`; see
  `internal/docscheck/lint_flags_keys_test.go`.

## Documentation style

User-facing documentation uses US English (`license`, `behavior`, `recognized`), the serial comma, `Linux x86-64` in prose (`linux/amd64` in code and build targets), and consistent word forms: `filesystem`, `throwaway`, `dry-run` (CLI and adjective) / `dry run` (noun), `strict loader`, `acting parties`, `sanitized`, and `standard input`/`standard output`/`standard error`.

## Commit trailers

When a commit addresses an issue in this repository, fully or in part,
add a `Refs` trailer for that issue, on its own line, after the commit
body:

```text
Refs: #12
```

Use the issue number only, with a leading `#`. If one commit addresses
two issues, use two `Refs` lines. If the issue should stay open for
remaining work, do not use a closing keyword such as `Fixes`, `Closes`, or
`Resolves`; GitHub closes the issue when a commit with one of those
keywords reaches the default branch.

Keep trailers minimal: `Signed-off-by` is required, and an optional `Refs` trailer may link an issue. Do not add other trailers.

`Refs` is a convention. `./ci.sh` and `.github/workflows/ci.yml`
do not check for it.

## Developer Certificate of Origin

```text
Developer Certificate of Origin
Version 1.1

Copyright (C) 2004, 2006 The Linux Foundation and its contributors.

Everyone is permitted to copy and distribute verbatim copies of this
license document, but changing it is not allowed.


Developer's Certificate of Origin 1.1

By making a contribution to this project, I certify that:

(a) The contribution was created in whole or in part by me and I
    have the right to submit it under the open source license
    indicated in the file; or

(b) The contribution is based upon previous work that, to the best
    of my knowledge, is covered under an appropriate open source
    license and I have the right under that license to submit that
    work with modifications, whether created in whole or in part
    by me, under the same open source license (unless I am
    permitted to submit under a different license), as indicated
    in the file; or

(c) The contribution was provided directly to me by some other
    person who certified (a), (b) or (c) and I have not modified
    it.

(d) I understand and agree that this project and the contribution
    are public and that a record of the contribution (including all
    personal information I submit with it, including my sign-off) is
    maintained indefinitely and may be redistributed consistent with
    this project or the open source license(s) involved.
```
