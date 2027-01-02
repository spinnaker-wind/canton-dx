# Security policy

**Who this is for / You will need.** Anyone who finds a security problem
in `cdx` or in this repository and wants to report it. Opening the
reporting form needs a free GitHub account.

## Reporting a vulnerability

Please report security vulnerabilities **privately** through GitHub
Security Advisories, using GitHub's private vulnerability reporting:

<https://github.com/spinnaker-wind/canton-dx/security/advisories/new>

On GitHub, the same form opens from the repository's **Security** tab
with **Report a vulnerability**. A report opened this way is visible only
to you and the repository maintainers.

GitHub Security Advisories is the sole reporting channel for this
repository; there is no separate email reporting address. Opening the
private form requires a free GitHub account (if you do not have one,
create one first).

Please **do not** share vulnerability details in an issue, pull request,
discussion, or other public thread: such threads are visible to everyone
who can read the repository, and the details could spread before a fix
exists. If the private reporting form is unavailable, the only exception
is opening an issue that states you have a security report and asks the
maintainer for a private channel, with no details of the problem.

## What to include

A useful report has as much of this as you can give:

- the commit SHA or version of `cdx` you used (`cdx version`);
- the operating system and architecture, and the Go, `dpm`, and Daml SDK
  versions if they matter for the problem;
- the command you ran, or the input file (scenario, policy, report) that
  triggers the problem;
- what happened, and what you expected to happen;
- the effect you think an attacker could achieve;
- steps to reproduce, or a small example, if you have them.

Please leave out secrets, tokens, passwords, and private data that are
not needed to understand the problem.

## What to expect

- The maintainer confirms that the report was received, in the private
  advisory thread on GitHub when the report came through that form.
- The maintainer looks at the report, decides whether it is a security
  problem, and works on a fix if it is.
- You are told the outcome. If the report is a security problem, the fix
  is recorded in the repository history, and a GitHub Security Advisory
  can be published once a fix is available.

No fixed response times are promised while the project is alpha.
Please give the maintainer a chance to fix the problem before sharing
details with anyone else.

## Supported versions

The current release is [`v0.4.0`](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0).
Security fixes are made on the `main` branch and go
into the next release. There are no maintained older release branches.

| Version | Supported |
|---|---|
| `v0.4.0` (latest release) | yes |
| `v0.3.0` | no |
| `v0.2.1` | no |
| `v0.2.0` | no |
| `v0.1.3` | no |
| `v0.1.2` | no |
| `v0.1.1` | no |
| `v0.1.0` | no |
| `main` | yes |

## Scope

This policy covers the `cdx` source code, the files it reads and
writes, and the build and CI scripts of this repository. Problems in
third-party software that `cdx` uses, such as the Go toolchain, the
Go modules, `dpm`, the Daml SDK, or the Canton sandbox, should also be
reported to their own maintainers; telling the `cdx` maintainer as well
helps decide whether `cdx` is affected.
