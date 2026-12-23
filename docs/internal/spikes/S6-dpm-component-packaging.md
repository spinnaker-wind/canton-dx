# S6: Minimal dpm component packaging and local install

- Status: Draft — pending a maintainer CI spike run
- Date: 2026-11-25
- Tags: dpm, component, packaging, spike
- **Who this is for:** Contributors and Continuous Integration (`CI`) maintainers. **You will need:** Go `1.27.4` and `dpm` `1.1.3` ([versions.env](../../../tooling/versions.env)).

This spike decides whether `cdx` can be packaged as a **`dpm` component**: a third-party plugin binary declared in `component.yaml` and invoked as `dpm cdx ...`. That packaging check does not change v0.1 distribution. Per the maintainers' v0.1 design decisions, this spike validates packaging with `dpm publish component --dry-run` plus a local-path component; the standalone `cdx` binary stays the v0.1 default; Open Container Initiative (`OCI`) and GitHub Container Registry (`GHCR`) publishing is deferred.

Cites below use `digital-asset/dpm` tag `1.1.3` at `2e3d92d8aa3544ce88d354324fdf284139359b00`.

## Question

Can a minimal `dpm` component (`component.yaml` plus a compiled `cdx` Go binary) be validated on `dpm` `1.1.3` with `dpm publish component --dry-run` and resolved from a local `daml.yaml` `components:` path, while v0.1 distribution remains the standalone `cdx` binary?

## Hypothesis

`component.yaml` is parsed in strict Yet Another Markup Language (`YAML`) mode and requires `apiVersion: digitalasset.com/v1`, `kind: Component`, and `spec.commands` with required `name` and `path` (`digital-asset/dpm@2e3d92d8aa3544ce88d354324fdf284139359b00:pkg/component/component.go#L20-L36`, `#L124-L130`, `#L170-L181`, `#L194-L207`; `pkg/schema/schema.go#L11-L30`). The command name in `spec.commands` is `cdx` with `path` pointing at the binary (`component.go#L124-L126`); `dpm cdx` invocation is `to verify` live. No `dpm-<name>` PATH-plugin lookup was found in `cmd/dpm/cmd/assistant.go` (no `LookPath` in that file; absence, `to verify`).

A project-level `components:` entry that points at a local OCI layout directory was not found. The accepted forms are `"<name>:<version>"`, `"oci://<reference>"`, or `{ name, path }` (`pkg/componentlist/componentlist.go#L15`, `#L92-L104`, `#L106-L114`). OCI layouts are read only by the hidden `dpm bootstrap` SDK-bundle command (`cmd/dpm/cmd/bootstrap/bootstrap.go#L17-L21`; `pkg/sdkbundle/sdkbundle.go#L39-L55`; `pkg/ocipuller/localpuller/puller.go#L92-L101`). `daml.yaml` `components:` accepts `{ name: cdx, path: <dir> }` (`pkg/damlpackage/damlproject.go#L39`). `override-components` is deprecated (`damlproject.go#L42-L43`, `#L112-L113`).

`dpm publish component --dry-run` validates packaging without pushing (`cmd/dpm/cmd/publish/component/component.go#L24-L27`, `#L84`). Live `--dry-run`, local-path resolution, exit code `6` forwarding, and 10-second `SIGTERM` teardown ([ADR 0007](../adr/0007-sandbox-backend.md)) remain `to verify`.

## Method

**Status: Draft — pending a maintainer CI spike run.** In the CI `sdk` job, build `./cmd/cdx` with Go `1.27.4` (`GOTOOLCHAIN=local`) into a scratch component directory next to a temporary `component.yaml` (`apiVersion: digitalasset.com/v1`, `kind: Component`, `spec.commands: [{ name: cdx, path: ./cdx, desc: canton-dx CLI }]`). Validate the manifest with `dpm publish component oci://127.0.0.1:0/cdx/cdx:0.0.1-dev -p linux/amd64=<dir> --dry-run` (no registry push). Optionally resolve the same directory through a temporary project `daml.yaml` `components: [{ name: cdx, path: <dir> }]` and run `dpm cdx --help` (`to verify` live). v0.1 distribution stays the standalone `cdx` binary (per the maintainers' v0.1 design decisions). Exit code `6` (`inconclusive`) forwarding and `SIGTERM` teardown inside `dpm`'s 10-second grace window remain `to verify` if the local-path invocation is exercised.

The following command is `illustrative` and **pending CI** (not yet executed). Validation timeout is 60 seconds:

```sh
# illustrative — not yet executed; validation timeout 60 s
GOTOOLCHAIN=local go build -o "$COMP_DIR/cdx" ./cmd/cdx
dpm publish component oci://127.0.0.1:0/cdx/cdx:0.0.1-dev -p "linux/amd64=$COMP_DIR" --dry-run  # to verify
# optional: daml.yaml contains components: [{ name: cdx, path: "$COMP_DIR" }]
# timeout 60 dpm cdx --help
```

## Test Matrix

| Case | Input / Action | Expected Outcome (`to verify`) |
|---|---|---|
| Strict `component.yaml` and `--dry-run` | `apiVersion: digitalasset.com/v1`, `kind: Component`, `spec.commands` (`name: cdx`, `path: ./cdx`) | `dpm publish component --dry-run` validates without a network push |
| Local-path `daml.yaml` `components:` | `components: [{ name: cdx, path: <dir> }]` + `dpm cdx --help` / `version` | `dpm` resolves the local component without GHCR and exits `0` |
| Exit code preservation | Subcommand returning exit code `6` (`inconclusive`) | `dpm cdx ...` exits `6` (not rewritten to `1`) |
| `SIGTERM` grace window | `SIGTERM` sent to `dpm` while child runs | Child cleans up and exits within 10 seconds |
| v0.1 default | Run the standalone `cdx` binary directly | Standalone `cdx` remains the v0.1 distribution; no OCI or GHCR publish |

## Pass / Fail Criteria & Fallbacks

- **Pass:** `dpm publish component --dry-run` and local-path `components:` validation succeed on `dpm` `1.1.3`, and the standalone `cdx` binary remains the v0.1 default. If local-path invocation is exercised, `dpm cdx --help` prints usage, exit code `6` propagates unchanged, and `SIGTERM` teardown finishes within 10 seconds.
- **Fail / Fallback:** If `--dry-run` or local-path `components:` fails on `dpm` `1.1.3`, keep the standalone `cdx` binary as the v0.1 default (still invoking `dpm build` and `dpm sandbox` as subprocesses) and leave component publishing deferred.
- **Maintainer intake dependencies:** None for the Go binary build and `dpm` `1.1.3`. Publishing to any OCI registry is deferred and would need a later maintainer decision.

## Open CI Checks

- [ ] Verify strict `component.yaml` validation with `dpm publish component --dry-run` on `dpm` `1.1.3` (`to verify`) (**pending CI**).
- [ ] Verify local `daml.yaml` `components:` (`{ name, path }`) resolution if exercised (`to verify`) (**pending CI**).
- [ ] Confirm the standalone `cdx` binary remains the v0.1 default, and record that verdict (**pending CI**).
