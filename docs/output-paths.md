# Output paths (`--report` and `--junit`)

**Who this is for / You will need.** Anyone passing `--report` or `--junit` to `cdx test` (including in CI).

## Trusted-directory rule

Every output file must live inside an **existing, trusted directory** that you own. `cdx` refuses paths that:

- contain `..` segments,
- name a symbolic link, directory, or other non-regular file,
- point to the scenario file itself or collide with `--golden`, or
- live in a directory that does not exist yet (create it first with `mkdir -p out`).

## How files are written

`cdx` writes JSON reports and JUnit XML through a confined directory handle (`os.Root`): it creates a same-directory temporary file with mode `0600`, calls `fsync`, and atomically renames it into place. A failed write never leaves a partial report behind and exits with code `2` (environment).
