# canton-dx

**Catch Daml privacy bugs before your contracts ship.**

On Canton, privacy is part of the contract model: who sees a contract depends on its signatories, its observers, and the choices exercised around it. That makes privacy bugs easy to write and hard to notice, because one extra observer can reveal a contract to a party who should never see it, while tests that only check outcomes keep passing.

`canton-dx` (the `cdx` command) turns your privacy expectations into tests. You describe a multi-party scenario in YAML, say what each party should and should not see and who must authorize each step, and `cdx test` runs it on a fresh local sandbox. If a party sees something it shouldn't, the run fails, and so does your CI.

Here is the kind of change it catches. One edit adds Carol to a contract's watchers in the scenario, and `cdx matrix` shows the difference:

```text
# Before
  template     Alice    Bob      Carol
  C11:Guarded  visible  visible  not visible

# After
  template     Alice    Bob      Carol
  C11:Guarded  visible  visible  visible
```

Notice Carol's column: she moves from `not visible` to `visible`. The create still commits, so a test that only checks outcomes stays green. The matrix makes the leak obvious at a glance, and because the scenario says Carol must not see `C11:Guarded`, `cdx test` fails the run.

With `cdx`, you can:

- assert per-party visibility, authorizers, and expected failures at each step;
- declare invariants that must hold at every step of a scenario;
- write JUnit and JSON reports, and compare a run against a golden file;
- preview a single command with `cdx dry-run`, without committing it;
- look up Canton and Daml ledger error codes offline with `cdx explain`;
- give AI coding agents a read-only MCP server with `cdx mcp`.

No install is needed to see this for yourself: the [two-minute read-only tour](docs/tour.md) walks through a leak being caught, using captured output. When you are ready to run scenarios, you need Linux x86-64 or Linux ARM64 and a local `dpm sandbox`. A passing run is a regression test for your Daml model, not an audit; [what `cdx` does not claim](docs/what-cdx-does-not-claim.md) sets out the full scope. CI on native `linux/arm64` runners runs the Go tests, a smoke test of the release binary, and live sandbox checks. See the [`linux/arm64` workflow](https://github.com/spinnaker-wind/canton-dx/blob/main/.github/workflows/arm64.yml).

## Where to go next

- **New here?** Take the [two-minute tour](docs/tour.md), then [install `cdx` from the v0.4.0 release](docs/installation.md#install-from-the-v040-release) and [run your first scenario](docs/quickstart.md).
- **Want to catch a leak yourself?** Follow [Tutorial 2: catch a privacy leak](docs/tutorials/02-catch-a-privacy-leak.md).
- **Setting up CI?** Read [installation](docs/installation.md) and [how to run `cdx` in CI](docs/how-to/run-in-ci.md).
- **Prefer a website?** The same documentation is on the [documentation site](https://spinnaker-wind.github.io/canton-dx/). The [v0.4.0 release](https://github.com/spinnaker-wind/canton-dx/releases/tag/v0.4.0) has the prebuilt binaries.
- **Using AI coding agents?** [Connect an MCP client](docs/how-to/mcp-client.md) to the read-only server.
- **Curious about the name and the story?** Read [About canton-dx](docs/about.md).
