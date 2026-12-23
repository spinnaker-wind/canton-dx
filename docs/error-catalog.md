# The error catalog

**Who this is for / You will need.** Anyone who reads, edits or builds on the
list of Canton and Daml error codes that `cdx` explains. To read it you need
nothing but a text editor. To change it you need the Go toolchain of this
repository (the tests are `go test ./internal/errcatalog/`).

The catalog is **data and a read-only library**. It does not contact a ledger
or a network, runs no other program, and never fetches the links it holds.
The command `cdx explain`, which prints catalog entries, landed in slice
available (see [cdx-explain.md](cdx-explain.md)); this page
describes the catalog and the Go package `internal/errcatalog` that
`cdx explain` uses.

## What it is for

When a ledger rejects a command, the answer carries a Canton error id such as
`CONTRACT_NOT_FOUND` (in the `code` field of a JSON Ledger API
`JsCantonError`, or in the status details of a gRPC error). The catalog maps
such an id to text that was written and reviewed here: a one-line summary, the
likely Daml or system cause, what to try next, and links to the Canton
documentation and to the Canton source that defines the code. It never repeats
the server's own message text, so nothing a remote ledger sends can reach a
terminal through it.

Product v0.1.0 ships 10 entries (about 30 are planned for v0.2). Every code is
a real Canton 3.x error id. The category, the gRPC status and the explanation of
each entry come from the Canton source at the pinned release tag (the entry's
`source_url`) and from the Canton documentation (`docs_url`).

## The ten entries

| Code | cdx category | Canton category (id, gRPC status) | What it means |
|---|---|---|---|
| `UNAUTHENTICATED` | authorization | AuthInterceptorInvalidAuthenticationCredentials (6, UNAUTHENTICATED) | No usable JWT on a participant that enforces authentication. |
| `PERMISSION_DENIED` | authorization | InsufficientPermission (7, PERMISSION_DENIED) | The token is valid but does not authorize the command or read. |
| `DAML_AUTHORIZATION_ERROR` | authorization | InvalidIndependentOfSystemState (8, INVALID_ARGUMENT) | The Daml model needs authority from parties that were not in `actAs`. |
| `CONTRACT_NOT_FOUND` | not_found | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | A used contract is unknown, not visible to the submitters (for example only divulged), or archived. Shown by `corpus/c05-divulgence`. |
| `LOCAL_VERDICT_LOCKED_CONTRACTS` | contention | ContentionOnSharedResources (2, ABORTED) | Another in-flight transaction holds a lock on an input contract; retry. |
| `CONTRACT_NOT_ACTIVE` | interpretation | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | The transaction uses a contract it already consumed earlier in the same transaction. |
| `TEMPLATE_PRECONDITION_VIOLATED` | interpretation | InvalidIndependentOfSystemState (8, INVALID_ARGUMENT) | A create broke the template's `ensure` clause. |
| `UNHANDLED_EXCEPTION` | interpretation | InvalidGivenCurrentSystemStateOther (9, FAILED_PRECONDITION) | Daml code threw (assert, abort, error) and nothing caught it. |
| `PACKAGE_SELECTION_FAILED` | environment | InvalidGivenCurrentSystemStateOther (9, FAILED_PRECONDITION) | No usable set of vetted package versions for the submitters and informees. |
| `PACKAGE_NOT_FOUND` | environment | InvalidGivenCurrentSystemStateResourceMissing (11, NOT_FOUND) | The request names a package that is not on the ledger. |

## The file

The catalog is `internal/errcatalog/catalog.yaml`. It is compiled into the
`cdx` binary with `go:embed` and is never read from the working directory or
from disk at run time. The specification (section 14) names the location
`errors/catalog.yaml` at the repository root; `go:embed` cannot reach outside
a package directory, so that file is a **byte-for-byte copy**, and the test
`TestRootMirrorIsByteIdentical` fails when the two differ. To change the
catalog, edit `internal/errcatalog/catalog.yaml` and copy it over
`errors/catalog.yaml`.

```yaml
version: 1
errors:
  - code: CONTRACT_NOT_FOUND
    category: not_found
    canton_category: InvalidGivenCurrentSystemStateResourceMissing
    canton_category_id: 11
    grpc_status: NOT_FOUND
    summary: "One line, at most 200 characters."
    cause: "The likely Daml or system cause, at most 600 characters."
    remediation:
      - "What to try first."
    docs_url: "https://docs.canton.network/appdev/reference/error-codes"
    source_url: "https://github.com/digital-asset/canton/blob/v3.7.4/..."
    signals:
      - "A literal phrase of the server text, 12 to 120 characters"
    corpus:
      - "c05-divulgence"
```

| Key | Rule |
|---|---|
| `version` | The integer `1`. |
| `code` | The Canton error id, `^[A-Z][A-Z0-9_]{2,63}$`. Unique in the file. |
| `category` | One of `input`, `environment`, `authorization`, `contention`, `not_found`, `interpretation`, `policy`, `internal` (SPEC section 9). |
| `canton_category`, `canton_category_id`, `grpc_status` | The Canton `ErrorCategory` name, its numeric id and its gRPC status. The three must agree with the table in `internal/errcatalog/load.go`, which catches a typo in any of them. The id is the `errorCategory` of a `JsCantonError`. |
| `summary`, `cause` | One line each, 200 and 600 characters at most. |
| `remediation` | 1 to 6 lines of at most 300 characters, in the order to try them. |
| `docs_url`, `source_url` | Static https links. Host allowlist: `docs.canton.network` and `github.com/digital-asset/`. No port, user name, query, fragment or percent escape. Never fetched. |
| `signals` | Optional, at most 5 literal phrases (12 to 120 characters, case sensitive), unique across the catalog. They identify the code in raw server text when the code itself is missing. They are never patterns. |
| `corpus` | Optional names of `corpus/<name>` cases that show the code. A test checks that each directory exists. |

All text is printable ASCII on one line. The two files must be ASCII with
line feed (or carriage return plus line feed) line ends.

## How the loader protects itself

`Load` follows the strict YAML pattern of the scenario loader
(`internal/scenario/yaml.go`), with a stricter byte rule. It fails closed: any
input it cannot classify is refused, and an error names only an entry number, a
field name or a line number, never catalog text.

| Check | Limit or rule |
|---|---|
| Size | At most 256 KiB (262,144 bytes). |
| Bytes | Printable ASCII, line feed and carriage return only. This refuses NUL, other control bytes (so ANSI escapes), tabs, DEL, a byte order mark, bidi controls, invalid UTF-8 and every non-ASCII character. A YAML escape that would produce such a character inside a string (`"\x1b"`, `"\u202e"`) is refused too. |
| Documents | Exactly one YAML document. |
| Anchors, aliases, merge keys, tags, nulls | Refused (this closes alias bombs). |
| Depth and size | At most 8 levels and 5,000 nodes, checked before any value is read. At most 100 entries. |
| Keys | Only the keys above; an unknown key, a repeated key or a non-string key is refused; the required keys must be present. |
| Typed decode | A second, strict decode (`KnownFields`) into private structs, after the node pass accepted the bytes. |
| Field rules | The table above, plus unique codes and signal phrases. |

## The Go API

| Function | What it does |
|---|---|
| `Embedded()` | The catalog compiled into the binary, parsed once. |
| `Load(data)` | Parses and validates a catalog; used by tests and by `Embedded`. |
| `(*Catalog).Lookup(code)` | The entry for a code, after trimming space and upper-casing ASCII letters (`contract_not_found` finds `CONTRACT_NOT_FOUND`). Unknown, malformed or oversized input is simply "not found". |
| `(*Catalog).Match(text)` | The entry for raw error text (at most 256 KiB, valid UTF-8, no NUL): first a whole-word token equal to a code, else the earliest literal `signals` phrase. It compiles no pattern from the input or the catalog, so there is no regular-expression denial of service, and it never returns the input text. |
| `DisplayCode(s)` | For a code the catalog does not hold: strips terminal escapes and control and bidi characters, replaces line breaks with spaces, caps the result at 128 characters, and returns it quoted in plain ASCII. Use it instead of printing the code directly. |
| `Entries()`, `Codes()`, `Len()` | Read access. Every `Entry` returned is a copy. |

The package imports none of `net`, `net/http`, `os/exec`, `syscall`,
`text/template`, `html/template`, `internal/ledger` or `internal/backend`. A
test (`TestImportGuard`) enforces it, and `TestImportGuardTwin` proves the guard
catches a planted import.

## Adding or changing an entry

1. Take the code, category and explanation from the Canton source or
   documentation, and cite them in `source_url` and `docs_url`. Never invent a
   code, a message or a link. If the source gives no fixed message text, leave
   `signals` empty; the entry is then found by its code.
2. Edit `internal/errcatalog/catalog.yaml`, then copy it to
   `errors/catalog.yaml`.
3. Add a hand-labelled `JsCantonError` fixture and the code to the pinned list
   in `internal/errcatalog/catalog_test.go`. The tests compare the catalog with
   that explicit list, so adding or removing an entry without updating it fails.
4. Run `./ci.sh all-go`.
