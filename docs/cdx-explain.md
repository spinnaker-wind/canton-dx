# `cdx explain`: explain a Canton or Daml ledger error

**Who this is for / You will need.** Anyone who has a Canton or Daml error
code, a saved JSON Ledger API error body, or a log line with an error in it,
and wants to know what it means and what to try. You need a `cdx` build.
`cdx explain` needs no dpm, SDK, JDK, ledger or network.

`cdx explain` is a local lookup in the error catalog built into `cdx`. It
does not contact a ledger or a network and runs no other program.

## Synopsis

```text
cdx explain <code|file|->
```

| Argument | Meaning |
|---|---|
| `code` | A Canton error id, for example `CONTRACT_NOT_FOUND`. ASCII letter case and surrounding spaces do not matter. |
| `file` | A file in the current directory that holds a saved JSON Ledger API error body (`JsCantonError`), a bare code, or raw error text such as a log line. |
| `-` | Read the same content from standard input. |
| `-h`, `--help` | Print the help. |

**Code or file?** An argument that is a well-formed code (3 to 64
characters of ASCII letters, digits and `_`, starting with a letter) is
looked up as a code. Any other argument is read as a file. To read a file
whose name is itself a well-formed code, write it with `./`, for example
`./CONTRACT_NOT_FOUND`.

## How a file or standard input is read

- At most 256 KiB (262,144 bytes). Larger input exits 4. Exactly 256 KiB is
  accepted.
- A file path is relative to the current directory and is read through the
  confined reader of `cdx`: absolute paths, `..`, symbolic links,
  directories and other non-regular files are refused (exit 4). Standard
  input is read with the same cap.
- The content must be valid UTF-8 text without NUL, and not empty.
- If the content is one bare code, it is looked up as a code.
- If it starts with `{`, it must be exactly one JSON `JsCantonError`
  object with no unknown fields and nothing after it. Its `code` field is
  looked up. If there is no `code`, the text is searched as raw text.
- Otherwise the text is searched for a whole word equal to a catalog code,
  then for one of the catalog's literal signal phrases (see
  [error-catalog.md](error-catalog.md)). The output then adds a line
  `matched by: code` or `matched by: signal`.

## Output

For a known code, the output is catalog text only: the code, the `cdx`
category, the Canton category with its id and gRPC status, a summary, the
likely cause, numbered remediation steps, and links to the Canton
documentation and source. The links are printed, never fetched.

```text
CONTRACT_NOT_FOUND
category: not_found
canton category: InvalidGivenCurrentSystemStateResourceMissing (11, gRPC NOT_FOUND)

summary:
  ...
```

The server's own message text (the `cause` of a `JsCantonError`, or the
text of a log line) is **never repeated**, on success or on error paths.
Only catalog text and the matched code are printed.

**Unknown code.** A well-formed code that the catalog does not hold is a
normal result: exit 0, the code shown sanitized, capped at 128 characters
and quoted, and a generic message:

```text
Unknown error code "NOT_A_REAL_CODE".

No catalog entry. This is not one of the 10 Canton error codes cdx explains in v0.1.0; see the Canton error code documentation for details.
```

Sanitizing removes terminal escape sequences, control characters and
bidirectional controls, so a hostile code cannot recolour or reorder the
terminal. Raw text that names no catalog code and no signal phrase prints
`Unknown error.` with the same generic message and exits 0.

## Remote lookup is not supported

The specification lists `--endpoint` and `--command-id` for looking up a
command on a remote ledger. Remote endpoints are deferred. Both flags, in
any spelling (`-endpoint`, `--endpoint=...`, and the same for
`--command-id`), exit 4 and print exactly one line:

```text
remote lookup not supported until #72
```

## Examples

```sh
# illustrative
cdx explain CONTRACT_NOT_FOUND
cdx explain error.json
cdx explain - < error.log
```

## Exit codes

| Code | When |
|---|---|
| 0 | An entry was printed, an unknown code or unrecognized text was reported, or help was printed. |
| 4 | Invalid input: no argument or more than one; an unknown flag; `--endpoint` or `--command-id`; a malformed code that is not a readable file; a file that is missing, oversized, refused or unreadable; standard input that cannot be read or is oversized; empty input; input that is not valid UTF-8 text; a single malformed word; JSON that is not exactly one valid `JsCantonError` object. |
| 2 | Standard output cannot be written. |
| 10 | Internal error: the catalog built into `cdx` does not load. |

## Safety checks in the tests

- Golden output for each of the 10 catalog entries, written from the
  catalog text, for lookup by code and from a JSON error body.
- `--endpoint` and `--command-id` exit 4 with the one-line message.
- A planted fake secret and ANSI and bidirectional sequences in file and
  standard input content never appear in standard output or error output;
  control and bidirectional characters in command-line tokens are printed
  only in escaped, quoted form.
- An import guard checks that the explain command files and
  `internal/errcatalog` import none of `net`, `net/http`, `os/exec`,
  `syscall`, `text/template`, `html/template`, `internal/ledger` or
  `internal/backend`, and a planted-import twin proves the guard catches
  each of them.
