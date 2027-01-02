# How to start a Daml project with `cdx new`

**Who this is for / You will need.** A Daml developer who wants a new
project that `cdx test` can check straight away, starting from nothing but
a `cdx` build. To create the files you need only `cdx` and a terminal. To
build the project and run its scenario afterwards you also need the pinned
dpm 1.1.3, Daml SDK 3.7.4, and JDK 21 (see the [Installation guide](../installation.md)).

**Use this when:** you want the project layout, the `daml.yaml` pin, a
Daml Script test, and a scenario with visibility assertions written for
you, instead of copying them from a corpus case.

`cdx new` writes files only. It contacts no ledger or network, runs no
other program, and never runs `git`. The full reference, with the name
rules and every file a template writes, is the [cdx new reference](../cdx-new.md).

## 1. Install `cdx`

Install the prebuilt `cdx` binary from the [v0.4.0 release](../installation.md#install-from-the-v040-release) and put it on your `PATH` (no Go required). If you prefer to build from source instead, follow [Build from source](../installation.md#build-from-source).

## 2. Create the project in an empty directory

The block below works in a fresh temporary directory, with `cdx` on your
`PATH`. It runs `cdx new` twice: the second run shows what happens when the
name is already taken. In your own work, run `cdx new NAME` in the directory
where the new project should go.

```sh
work=$(mktemp -d)
(
  cd "$work"
  cdx new demo-notes
  echo "exit $?"
  cdx new demo-notes
  echo "exit $?"
)
rm -rf "$work"
```

The first `cdx new` creates `demo-notes/` from the default template
`basic` and prints the files it wrote, then the next steps:

```text
Created demo-notes/ from template "basic":
  demo-notes/.gitignore
  demo-notes/README.md
  demo-notes/daml.yaml
  demo-notes/daml/Main.daml
  demo-notes/daml/MainTest.daml
  demo-notes/scenarios/main.scenario.yaml

Next steps:
  cd demo-notes
  dpm build
  dpm test
  cdx test scenarios/main.scenario.yaml
```

and `echo "exit $?"` prints `0`.

The second `cdx new demo-notes` finds the directory that the first one
created. `cdx new` never writes into anything that already exists, so it
changes nothing and writes this to standard error:

```text
cdx: new: "demo-notes" already exists in this directory; cdx new never writes into an existing file, directory or symbolic link. Choose another name or remove it first.
```

Then `echo "exit $?"` prints `4` (invalid input).

## 3. Choose the other template, if you need it

`--template multi-party` writes a propose-accept workflow between two
parties, with a third party that must see nothing:

```sh illustrative
cdx new --template multi-party my-workflow
```

`--no-git` is accepted and ignored, because `cdx new` never runs `git`.

## 4. Build and run the generated scenario

Inside the new project, with dpm, the SDK and the JDK installed:

```sh illustrative
cd demo-notes
dpm build
dpm test
cdx test scenarios/main.scenario.yaml
```

`cdx test` exits 0 when every assertion of the scenario passes and 1 when
one fails. The generated `README.md` describes a quick mutation check: in
a copy of the project, move `Bob` from a `visible` block to the matching
`not_visible` block, and `cdx test` on the copy must then exit 1. A larger
example built from the `multi-party` template is
[vault-starter-privacy](../../examples/vault-starter-privacy/README.md).

## If it does not work

| You see | Cause and fix |
|---|---|
| `cdx: new: invalid project name "..."` (exit 4) | The name breaks the name rules: use 1 to 64 characters of lowercase letters, digits and single hyphens, start with a letter, and start every part after a hyphen with a letter. For example `my-project`. |
| `... already exists in this directory ...` (exit 4) | Something with that name is already there, even an empty directory or a symbolic link. Choose another name, or move or remove the existing one yourself. |
| an unknown template or option (exit 4) | The templates are `basic` and `multi-party`. Run `cdx new --help` for the options. |

## Start from a compiled DAR with `cdx init`

If you already have a compiled `.dar`, `cdx init DAR` writes a starter
privacy scenario for one of its templates without overwriting an existing
file. It fills record, enum, and variant fields with starter values, and a
ContractId field with a reference to a contract created by an earlier step
that it adds to the scenario. Review the starter values, including enum
constructors and variant tags, before you rely on the scenario.

To scaffold a particular template instead of the one `cdx init` chooses,
pass `--template Module:Template`. The name is exact and case-sensitive,
and it must name a template in the DAR's main package:

```sh illustrative
cdx init --template Structured:Invoice --out scenarios/invoice.scenario.yaml .daml/dist/init-structured-fields-0.0.1.dar
```

If you repeat `--template`, the last value wins.

An unknown template, a malformed name, or a template whose fields cannot
be filled exits 4 and writes no file. Without `--template`, `cdx init`
chooses a template as before. See the
[`cdx init` reference](../reference/cli.md#cdx-init).

## Related

- [cdx new reference](../cdx-new.md) — name rules, template file listings, and exit codes
- [Scenario file format](../scenario-format.md) — scenario YAML keys and assertion syntax
- [How to explain a ledger error](explain-an-error.md) — look up Canton and Daml error codes
