# How to explain a ledger error with `cdx explain`

**Who this is for / You will need.** Anyone who has a Canton or Daml
error code, a saved JSON Ledger API error body, or a log line that holds
an error, and wants to know what it means and what to try next. You need
only a `cdx` build: `cdx explain` needs no dpm, SDK, JDK, ledger, or
network.

**Use this when:** a ledger command failed and you want the catalog's
summary, likely cause, and remediation steps, without pasting the error
into a search engine.

`cdx explain` looks the error up in the built-in **Canton and Daml ledger error catalog**. It
prints catalog text only and never repeats the server's own message
text. **Scope:** `cdx explain` covers Canton and Daml ledger error codes only. It does not cover `cdx`'s own `CDX-*` CLI/MCP diagnostic codes or report reason codes such as `OBSERVED-PRESENT`. If you pass one of those, it exits `4` and points you to [Troubleshooting](../troubleshooting.md#4-reason-codes-in-reports-and-matrices). The full reference is the [cdx explain reference](../cdx-explain.md), and
every catalog entry is listed in the
[Error catalog reference](../reference/error-catalog.md).

## 1. Install `cdx`

Install the prebuilt `cdx` binary from the [v0.4.0 release](../installation.md#install-from-the-v040-release) and put it on your `PATH` (no Go, JDK, or Daml SDK is needed for `cdx explain`). If you prefer to build from source, see [Build from source](../installation.md#build-from-source).

## 2. Explain a code you already have

```sh
cdx explain CONTRACT_NOT_FOUND
echo "exit $?"
```

Standard output is the catalog entry. Case and surrounding spaces in
the code do not matter.

```text
CONTRACT_NOT_FOUND
category: not_found
canton category: InvalidGivenCurrentSystemStateResourceMissing (11, gRPC NOT_FOUND)

summary:
  A contract used by the command is unknown, not visible to the submitters, or
  already archived.

cause:
  The Daml engine could not find a contract the command refers to. Either the
  participant does not know it, none of the submitting parties may see it (it
  was only divulged, never disclosed), or it was already archived. It also
  appears when another party archives the contract between your read and your
  use.

remediation:
  1. Check that the contract id is current: read the active contract set for
     the submitting party again before using it.
  2. If the party only witnessed the contract through a nested fetch, pass the
     contract as a disclosed contract with its created event blob.
  3. If another workflow may archive the contract, treat this as expected
     contention and re-read before retrying.

docs: https://docs.canton.network/appdev/reference/error-codes
source: https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/ConsistencyErrors.scala
corpus: c05-divulgence
```

and `echo "exit $?"` prints `0`. The `docs:` and `source:` links are
printed, never fetched.

## 3. Explain a saved error body or a log line

When you have the error as a file, give the file instead of the code.
The file may hold a saved JSON Ledger API error body, a bare code, or raw
error text such as a log line, and is at most 256 KiB. The path must be relative to the current directory; absolute paths, `..`, symbolic links, and non-regular files are refused.

To run the sample below, clone the repository (`git clone https://github.com/spinnaker-wind/canton-dx.git && cd canton-dx && git checkout v0.4.0`), which keeps sample error files under `cmd/cdx/testdata/explain/`. With your own saved error file, pass its relative path instead:

```sh
cdx explain cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt
echo "exit $?"
cdx explain - < cmd/cdx/testdata/explain/CONTRACT_NOT_FOUND.txt
echo "exit $?"
```

The first command reads the file. The second reads the same content from
standard input, because the argument is `-`. Both print the same entry as
step 2, with one extra line after the Canton category that says how the
code was found:

```text
CONTRACT_NOT_FOUND
category: not_found
canton category: InvalidGivenCurrentSystemStateResourceMissing (11, gRPC NOT_FOUND)
matched by: code

summary:
  A contract used by the command is unknown, not visible to the submitters, or
  already archived.

cause:
  The Daml engine could not find a contract the command refers to. Either the
  participant does not know it, none of the submitting parties may see it (it
  was only divulged, never disclosed), or it was already archived. It also
  appears when another party archives the contract between your read and your
  use.

remediation:
  1. Check that the contract id is current: read the active contract set for
     the submitting party again before using it.
  2. If the party only witnessed the contract through a nested fetch, pass the
     contract as a disclosed contract with its created event blob.
  3. If another workflow may archive the contract, treat this as expected
     contention and re-read before retrying.

docs: https://docs.canton.network/appdev/reference/error-codes
source: https://github.com/digital-asset/canton/blob/v3.7.4/community/ledger/ledger-api-core/src/main/scala/com/digitalasset/canton/ledger/error/groups/ConsistencyErrors.scala
corpus: c05-divulgence
```

and each `echo "exit $?"` prints `0`.

An argument that is a well-formed code (letters, digits and `_`, 3 to 64
characters, starting with a letter) is looked up as a code; any other
argument is read as a file. To read a file whose name is a well-formed
code, write it with `./`.

## 4. Read the answer for a code the catalog does not hold

```sh
cdx explain NOT_A_REAL_CODE
echo "exit $?"
```

A well-formed code that the catalog does not hold is a normal result. It
is shown cleaned of control characters, shortened if long, and in quotes, and the command still exits 0:

```text
Unknown error code "NOT_A_REAL_CODE".

No catalog entry. This is not one of the 10 Canton error codes in the cdx error catalog; see the Canton error code documentation for details.
```

## If it does not work

| You see | Cause and fix |
|---|---|
| exit 4 and a message on standard error | Invalid input: no argument or more than one, an unknown flag, a refused or unreadable file, input over 256 KiB, or input that is not valid text or JSON. Run `cdx explain --help`. |
| `remote lookup is not supported` (exit 4) | `--endpoint` and `--command-id` ask for a remote lookup, which this version does not support. Give a code, a file, or `-` instead. |

## Value-level inspection

`cdx explain` stays an offline catalog of Canton and Daml ledger error codes. It does not replay a transaction or show the values inside it. For witness explanations, use the separate `dpm trace` plugin; see [Using `dpm trace` next to `cdx`](../dpm-trace-interop.md). A value-level transaction debugger, `dpm debug`, is proposed in [Canton Dev Fund proposal 1387](https://github.com/canton-foundation/canton-dev-fund/pull/1387). It is not part of the pinned `dpm` 1.1.3 toolchain, and `cdx` does not include a value-level debugger.

## Related

- [cdx explain reference](../cdx-explain.md): the reference for `cdx explain`
- [The error catalog](../error-catalog.md): the catalog file and how to add an entry
- [Error catalog reference](../reference/error-catalog.md): all 10 built-in Canton and Daml error entries
- [Troubleshooting](../troubleshooting.md): `CDX-*` codes and report reason codes
