# cmd/cdx golden files

Each `*.txt` file is the text one `cdx` invocation must write to one
stream, once the placeholders below are replaced. The file name says which command and which stream
(`.stdout.txt` or `.stderr.txt`). The tests in `main_test.go` compare
them byte for byte.

These placeholders are replaced before the comparison:

- `@SCOPE@` becomes `claims.Scope`, so the files do not have to repeat
  the long scope sentence and cannot drift from it.
- `@ARG@` and `@OPT@` become the Go-quoted argument or option the test
  passed in, so one file serves several inputs.
- `@HINT@` becomes the text after the cause line's full stop: empty,
  or a space and the `Did you mean "…"?` sentence.
- `@TMP@` becomes the test's temporary directory, in the `test-*`
  files that `testrun_test.go` compares (the `cdx test` pipeline).

There is no generator. Edit a golden by hand, then run
`go test ./cmd/cdx`. A change to any of these files is a change to the
user-visible wording of `cdx`, so it needs a reviewer who reads the
sentence, not just the diff.
