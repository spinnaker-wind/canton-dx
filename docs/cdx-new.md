# `cdx new`: scaffold a Daml project

**Who this is for / You will need.** Anyone starting a new Daml project to
test with `cdx`. You need a `cdx` build. To build and run the generated
project you also need the pinned dpm, Daml SDK 3.7.4 and JDK 21 (see the
repository README); `cdx new` itself needs none of them.

`cdx new` writes files only. It does not contact a ledger or a network,
runs no other program, and never runs `git`.

## Synopsis

```text
cdx new [--template basic|multi-party] [--no-git] NAME
```

It creates the directory `NAME` in the current directory and writes a new
project into it from a template built into the `cdx` binary.

| Flag | Meaning |
|---|---|
| `--template basic` | The default. One contract (`Main:Note`) with one signatory and one contract observer; the scenario checks that a third party sees nothing. |
| `--template multi-party` | A propose-accept workflow (`Main:Proposal`, its consuming `Accept` choice, and `Main:Agreement`) between two parties, with a third party that must see nothing. |
| `--no-git` | Accepted and ignored. `cdx new` never runs `git init`, so there is nothing to turn off. The flag exists because the specification lists it. |
| `-h`, `--help` | Print the help. |

## The project name

`NAME` is 1 to 64 characters: lowercase ASCII letters, digits and single
hyphens. It starts with a letter, and every part after a hyphen also starts
with a letter (`my-project`, `vault2-demo`). The same string becomes the
directory name, the Daml package name in `daml.yaml`, the scenario name,
and part of the DAR path `.daml/dist/NAME-0.0.1.dar`.

Refused (exit 4, nothing written): an empty name, `.`, `..`, any `/` or
`\`, spaces, a leading `-`, uppercase letters, `_`, `.`, a trailing or
double hyphen, a part that starts with a digit, control or non-ASCII
characters, a name longer than 64 characters, Windows device names
(`con`, `prn`, `aux`, `nul`, `com1`-`com9`, `lpt1`-`lpt9`), and the
names of the Daml packages every project depends on (`daml`,
`daml-prim`, `daml-stdlib`, `daml-script`). The rule is a subset of
`^[a-z][a-z0-9-]{0,63}$`, so every accepted name is also a valid Daml
package name.

## What is written

Both templates write the same file list:

| File | Content |
|---|---|
| `.gitignore` | Ignores `.daml/`, `.dpm/`, `.cdx/` and `log/` (build output and local tool state). |
| `README.md` | What the project contains and how to run it. |
| `daml.yaml` | Package manifest: `sdk-version` equal to the SDK pin of this `cdx` (`SDK_VERSION` in `tooling/versions.env`; a test fails if they differ), `name: NAME`, version `0.0.1`, the `daml-prim`, `daml-stdlib` and `daml-script` dependencies, and `--target=2.3`. No URL or remote dependency. |
| `daml/Main.daml` | The Daml model. |
| `daml/MainTest.daml` | A Daml Script test that `dpm test` runs. |
| `scenarios/main.scenario.yaml` | A `cdx` scenario (format version 1) with `visible`, `not_visible` and `authorizers` assertions. It parses with the strict scenario loader (a test checks this). |

Directories get mode 0755 and files 0644, set explicitly so the result is
the same under every umask; nothing is group- or world-writable and no file
is executable.

## How it writes, and what it never does

- The project directory is created with a single `mkdir`. If anything
  named `NAME` already exists (a file, a directory, even an empty one, or a
  symbolic link, even a dangling one), `cdx new` exits 4 and changes
  nothing.
- Every file is created with exclusive create (`O_CREAT|O_EXCL`), inside
  the new directory only, through a directory handle that cannot be escaped
  by `..` or a symbolic link.
- If a write fails part way, everything this run created is removed again,
  in reverse order, and nothing else: files next to `NAME` are never
  touched.
- The templates are compiled into the binary. Nothing is read from the
  current directory, your home directory or the network. Placeholders are
  replaced by plain text substitution; there is no template language.

## Next steps

```sh
# illustrative: needs dpm, the Daml SDK and JDK 21
cdx new my-project
cd my-project
dpm build
dpm test
cdx test scenarios/main.scenario.yaml
```

`cdx test` exits 0 when every assertion passes. The generated README
describes a quick mutation check: in a copy of the project, move `Bob` from
a `visible` block to the matching `not_visible` block and `cdx test` must
exit 1.

## Exit codes

| Code | When |
|---|---|
| 0 | The project was created, or help was printed. |
| 4 | Invalid input: no name or more than one, a refused name, an unknown `--template`, an unknown option, or `NAME` already exists. Nothing is written. |
| 2 | Environment: the current directory cannot be opened or written, or standard output cannot be written. What this run created is removed again. |
| 10 | Internal error: a template built into `cdx` is broken. |

## Where the templates live

The templates are in `internal/scaffold/templates/basic/` and
`internal/scaffold/templates/multi-party/`. The specification's layout puts
them in a top-level `templates/` directory, but `go:embed` cannot reach
outside its own package, so they live next to the code that embeds them as
the single copy. Every template file ends in `.tmpl` so no tool scanning
this repository mistakes it for a real project file. Golden files in
`internal/scaffold/testdata/` pin the exact file list, modes and sha256 of
each generated file.

## How CI checks the generated projects

The Go tests pin the files `cdx new` writes. The `sdk` CI job goes further: `./ci.sh scaffold-check` generates every template into a temporary directory and runs `dpm build`, `dpm test` and `cdx test scenarios/main.scenario.yaml` **twice** on each (each run on its own fresh sandbox, each writing its normalized report with `--report`; the two reports must be byte-identical), with the pinned dpm and Daml SDK. It also plants a failing twin (a generated scenario whose expected authorizer is wrong) that must make `cdx test` exit exactly 1. `./ci.sh scaffold-selftest` tests that harness without dpm or Java. If you change a template, keep the line that the twin changes (the authorizer of the first step of the `basic` scenario); the selftest fails with a clear message if it moves. See [ci-process-hardening.md](ci-process-hardening.md), section 6.
