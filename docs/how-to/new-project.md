# How to start a Daml project with `cdx new`

**Who this is for / You will need.** A Daml developer who wants a new
project that `cdx test` can check straight away, starting from nothing but
a `cdx` build. To create the files you need only `cdx` and a terminal. To
build the project and run its scenario afterwards you also need the pinned
dpm 1.1.3, Daml SDK 3.7.4 and JDK 21 (see the [quickstart](../quickstart.md)).

**Use this when:** you want the project layout, the `daml.yaml` pin, a
Daml Script test and a scenario with visibility assertions written for
you, instead of copying them from a corpus case.

`cdx new` writes files only. It contacts no ledger or network, runs no
other program and never runs `git`. The full reference, with the name
rules and every file a template writes, is [cdx-new.md](../cdx-new.md).

## 1. Build `cdx`

If you installed `cdx` from the [v0.1.1 release](../installation.md#install-from-the-v011-release), skip this step and use `cdx` in place of `./cdx` below.

From the repository root:

```sh
# illustrative
GOTOOLCHAIN=local go build -o cdx ./cmd/cdx
```

## 2. Create the project in an empty directory

The block below works in a fresh temporary directory, so it leaves this
checkout unchanged. `repo` remembers the repository root, so `"$repo/cdx"`
is the binary you built in step 1. In your own work, run `cdx new NAME`
in the directory where the new project should go.

```sh
repo=$PWD
work=$(mktemp -d)
cd "$work"
"$repo/cdx" new demo-notes
echo "exit $?"
"$repo/cdx" new demo-notes
echo "exit $?"
cd "$repo"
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
changes nothing, writes this to standard error:

```text
cdx: new: "demo-notes" already exists in this directory; cdx new never writes into an existing file, directory or symbolic link. Choose another name or remove it first.

Scope: ledger-model visibility for this scenario, party set, API query and read interval. Not evidence about which validators host or see data, synchronizer metadata (routing, sizes, timing), off-ledger leaks (backends, logs, PQS, disclosure blobs, JWT scopes), or production privacy. A passing run is a regression test for the Daml model, not an audit.
```

and `echo "exit $?"` prints `4` (invalid input).

The snippet harness (`internal/docscheck`, part of `go test ./...`) runs
this block in a temporary directory and compares both outputs and both
exit codes with the text on this page.

## 3. Choose the other template, if you need it

`--template multi-party` writes a propose-accept workflow between two
parties, with a third party that must see nothing:

```sh
# illustrative: creates a project in the current directory
cdx new --template multi-party my-workflow
```

`--no-git` is accepted and ignored, because `cdx new` never runs `git`.

## 4. Build and run the generated scenario

Inside the new project, with dpm, the SDK and the JDK installed:

```sh
# illustrative: needs dpm, the Daml SDK and JDK 21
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

## Related

- [cdx-new.md](../cdx-new.md): the reference for `cdx new`
- [scenario-format.md](../scenario-format.md): the scenario file format
- [How to explain a ledger error](explain-an-error.md)
