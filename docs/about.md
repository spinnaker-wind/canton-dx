# About canton-dx

**Catch Daml privacy bugs before your contracts ship.**

`canton-dx` is a local testing tool for Daml models on Canton. This page tells the short story behind its name, how you run it, and the design ideas that shape it.

## What "DX" stands for

`DX` stands for **Developer Experience**. The project set out to build a batteries-included local development experience for Daml on Canton, so that checking a model's behavior does not mean assembling your own scripts and tooling first.

Informally, we also like to think of it as a little **Developer Extra**: the safety checks it adds to local testing, sitting beside the tools you already use. The privacy checks are the heart of it. A transaction can commit while a contract quietly becomes visible to a party who should never see it, and `cdx` is built to notice.

## How you run it

The command-line tool is `cdx`. You run it directly, for example `cdx test scenarios/main.scenario.yaml`. The name was also chosen so that `cdx` could later run as a `dpm` plugin (`dpm cdx`). That is not supported yet; use the standalone `cdx` binary. The [Installation guide](installation.md) shows how to install the release binary or build it from source.

## A little naming trivia

- **Why not `ctnx` or `canton-tx`?** Early reviews suggested both. They were set aside because nobody checked the reviewers' claim that the names were free, and because `ctnx` was less memorable. `canton-tx` also reads like a transaction tool, which could suggest that the tool builds or submits transactions rather than testing them.
- **Why `@canton-dx/cli` on npm?** The unscoped `cdx` name on npm already belongs to the Internet Archive's CDX index parser. If an npm wrapper is ever published, it will use the scoped name `@canton-dx/cli`.

## Design philosophy

**Deterministic local regression tests.** `cdx test` runs each scenario on a fresh local sandbox and checks every assertion the same way every time. Your privacy expectations live in the scenario file, so they can be reviewed, versioned, and run in CI like any other test.

**Fail closed when the evidence is unclear.** A `not_visible` or `never` assertion passes only when the party's own read and the ledger model agree that the party did not see the template. If the evidence is not enough to decide, the result is inconclusive, and an inconclusive result fails the run rather than passing quietly.

**Read-only support for AI coding agents.** `cdx mcp` gives AI coding agents a read-only MCP (Model Context Protocol) server, so an agent can inspect scenarios and results without changing your project or committing anything to a ledger.

**Honest boundaries.** A passing run is a regression test for your Daml model, not an audit. [What `cdx` does not claim](what-cdx-does-not-claim.md) sets out exactly what a result does and does not show.

## Where to go next

- **See it in action:** take the [Two-minute read-only tour](tour.md).
- **Run it yourself:** follow the [Quickstart](quickstart.md).
- **Catch a leak hands-on:** follow [Tutorial 2: Catch a privacy leak](tutorials/02-catch-a-privacy-leak.md).
- **Using AI coding agents?** [Connect an MCP client](how-to/mcp-client.md) to the read-only server.
- **What comes next?** The [Roadmap](roadmap.md) lists planned work by theme (Now, Next, and Later), with no fixed dates.
