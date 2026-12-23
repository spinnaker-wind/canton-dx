# ADR 0008: PriceFeed compatible with the Canton Data Standard PublishedDataPoint

- Status: Proposed
- Date: 2026-11-24
- Tags: oracle, pricefeed, data-standard, design, v0.2

**Nothing in this ADR has shipped.** It is a design proposal for the
price feed of the future reference lending-market example, which is not
yet approved or started. It changes no code and adds no Daml package, DAR
(compiled Daml package archive) or other dependency. Every step is
**Planned** for product v0.2 and needs maintainer review and approval.

Numbered **0008**: 0001–0006 are reserved (see the note at the top of
[ADR 0007](0007-sandbox-backend.md)) and 0007 is the sandbox backend.

## Context and Problem Statement

Issue #1 asks for a price feed compatible with the Canton Data Standard
(CDS) `PublishedDataPoint`, keeping a 2-of-3 committee feed for the demo.

The design input is an external document, the *reference lending market
spec v0.2* (formerly "vault reference spec"), **not in this repository**.
This ADR does not cite its sections. Each rule it relies on is restated
here under a short name, and the rest of the ADR uses those names. The
oracle rules come from that spec's lessons from a July 2026 exploit of
another lender, which priced collateral from an exchange rate the
attacker could move and was left with bad debt.

- **Price-feed model:** a local `PriceFeed` interface with view
  `PriceView` (`provider`, `loanInstrument`, `collateralInstrument`,
  `price`, `publishedAt`, `round`); each market's parameters carry one
  maximum price age, `maxStaleness`; the price contract reaches a market
  by explicit disclosure, never by contract key, because the model uses
  no contract keys; closing a position needs no price only when its
  debt is 0.
- **Committee quorum:** M members, quorum N (demo 2-of-3), median (the
  middle value; for two, their midpoint) of one round; no single member
  can publish or stall the price, because one writer is one point of
  failure.
- **Deviation bounds:** a per-round deviation bound against the last
  accepted price, and a cumulative bound against a reference price, so
  that a run of small in-bound steps cannot ratchet the price.
- **Price checks:** reject stale prices, future timestamps, non-positive
  prices, the wrong instrument pair and replayed rounds.
- **Oracle privacy:** oracle members never see `Position` or `Treasury`.

No price feed or oracle code exists in this repository (search,
2026-11-24). The question: **what does "compatible" mean field by field,
who may publish or replace a price, and how are freshness, quorum and
reads checked, so v0.2 can implement and test it?**

### Terms used in this ADR

- **Daml**: Canton's smart-contract language. **Daml-LF**: the compiled
  form inside a DAR; a **target** is its version. **SDK** (software
  development kit): the Daml compiler and tools.
- **Template**: a contract type. **Party**: an identity on the ledger.
  **Signatory**: must authorize a contract's creation and always sees it.
  **Observer**: sees a contract without authorizing it. **Stakeholder**: a signatory or observer.
- **Choice**: an action on a contract. Its **controller** must authorize
  it; the party exercising it is the **actor**. A choice body has the
  authority of the contract's signatories plus its controllers. A
  **nonconsuming** choice leaves the contract active; a **consuming** one archives it.
- **Informee** of a transaction node: per the Canton ledger model
  (Verified facts), signatories and observers for a create; signatories,
  observers, actors and choice observers for a consuming exercise;
  signatories, actors and choice observers for a nonconsuming exercise;
  signatories and actors for a fetch. **Witness**: an informee of the node or of any action containing it. A party sees the nodes it witnesses.
- **Interface**: a type many templates implement; its **view** is the
  record readers get. **Package id**: the hash naming a compiled package.
  **Data-dependency**: a DAR a package compiles against.
- **Ledger time**: `getTime`, in microseconds. **Explicit disclosure**: a
  stakeholder shares a contract's created-event blob off-ledger; the
  submitter attaches it to its command without becoming a stakeholder.
  **Propose-Accept**: a proposal whose accept choice adds the accepter's authority.
- **Push / pull path** (CDS): a contract per data point / payloads signed
  off-ledger. **`AnyValue` tags** (`AVText`, ...) wrap payload values.
- **cdx scenario** / **observed** / **derived** / **`inconclusive`**: a cdx
  test; what ledger reads show; what cdx computes; their (failing) mismatch.

### Verified facts (pinned)

`CDS:path:line` = that file and line in
<https://github.com/kaikodata/canton-data-standard> at tag `v0.3.0`,
commit `a6077d6d0d5dcc1cb7e9bed05b5720f676a80cd5`.

- **Source.** `kaikodata` GitHub organization; copyright Challenger Deep
  SAS; Apache-2.0 (`CDS:LICENSE:2-3`, `DataPointV1.daml:1-2`);
  pre-release (`CDS:CHANGELOG.md:4`). v0.3.0 is dated 2026-11-05
  (`:6`); v0.2.0 = commit `56d06eb1fa1c945b78dda2bf96dae7e33bf326b8`,
  dated 2026-09-16 (`:84`). All four interface packages use SDK 3.4.11
  and Daml-LF target 2.1 (`CDS:interfaces/*/daml.yaml`).
- **Interface** (`CDS:interfaces/canton-data-standard-datapoint-v1/daml/DataStandard/DataPointV1.daml`):
  module `DataStandard.DataPointV1` (`:8`), view `PublishedDataPointView`
  (`:13`), interface `PublishedDataPoint` (`:30`). Fields, unchanged since
  v0.2.0 (`git diff v0.2.0 v0.3.0` on this file is empty):

  | Field | Type | Meaning (source comment) | Line |
  |---|---|---|---|
  | `distributor` | `Party` | The party that published the data | `:14` |
  | `publishedAt` | `Time` | When produced, not when the contract was created | `:17` |
  | `schemaVersion` | `Text` | Version of the `values` schema | `:20` |
  | `values` | `TextMap AnyValue` | The payload | `:24`, `Utils.daml:60` |
  | `metadata` | `Metadata` (`TextMap Text`) | Annotations, not part of the data | `:26`, `Utils.daml:207` |

  Its one choice, `PublishedDataPoint_Fetch`, is nonconsuming, takes
  `actor : Party`, controller `actor`, returns the view (`:37-42`). A
  plain `fetch` needs a stakeholder of the contract among the authorizers,
  so a disclosure-only reader must use this choice
  (`CDS:docs/consumer-guide.md:54-58`).
- **Quotes.** `schemaVersion = "quote-1"` with exactly `feedId`, `price`,
  `priceTime` (`CDS:interfaces/canton-data-standard-codecs/daml/DataStandard/Codecs/Quote.daml:60-72`);
  `valuesToQuote` rejects other fields (`:87-93`).
- **Metadata.** Push producers document how `price` is derived in
  `metadata` (`CDS:docs/producer-guide.md:180-185`), under keys prefixed
  with a DNS name (`:154-158`).
- **Reader checks.** Bound the ages of `publishedAt` and `priceTime`
  separately; reject a future `publishedAt` and `priceTime >
  publishedAt` (`CDS:docs/consumer-guide.md:93-99`). The reference reader
  calls the limits `maxQuoteAge`, `maxPriceAge` and uses `<=`
  (`CDS:examples/quote-consumer/daml/QuoteConsumer/Trading.daml:33-36,63-66`).
  CDS says `distributor` cannot be forged (`consumer-guide.md:86-87`), but
  the interface does not tie the view to the signatories (`DataPointV1.daml:12-42`).
- **Reads, refresh.** By disclosure or as an observer
  (`consumer-guide.md:65-82`); a stale id fails outright (`:80-82`);
  refresh is archive-and-replace (`CDS:docs/producer-guide.md:209-212`).
- **Package id is identity.** A v0.2.0 reader cannot fetch from a v0.3.0
  producer (`CDS:CHANGELOG.md:56-62`). CDS commits its DARs under `dars/`
  and CI checks them against a rebuild by package id (`CDS:README.md:64-67`).
- **Canton docs**: source of docs.canton.network, `canton-network/cf-docs`
  commit `d5537a5fdb18ec6c05995c3352b66b474380480e`. Only the Prelude page
  is marked "Updated 3.5.2"; the privacy page has no version. This
  repository pins SDK 3.7.4 (steps 3 and 4 check the pin). In
  `docs-main/overview/reference/ledger-model/privacy.mdx`: informee table
  (lines 40-46), witness definition (line 87). In
  `docs-main/appdev/reference/daml-standard-library/prelude.mdx`:
  `fromInterfaceContractId` does not check the template, and a later
  exercise "may fail" (lines 1684-1688); `fetchFromInterface` returns
  `None` on a mismatch (lines 1731-1734).
- **CAPS draft** (canton-foundation/cips pull request 283, head
  `276faa9a19d7ae7fd3d96833368dc06bcadd6320`, file
  `cip-redstone-caps/cip-redstone-caps.md`): depends on CDS `utils-v1` and
  `datapoint-v1` 0.3.0 (lines 185-190); corroborates the informee rule
  (lines 86-89, 473-476).
- **This repository.** SDK 3.7.4 (`tooling/versions.env`); the only Daml code is `daml/m0-smoke`.

### Context (unpinned, checked 2026-11-24)

- Canton Development Fund pull request 113, "Proposal: Data Standard",
  merged 2026-05-27 (merge commit `b49a963b2040ede2f955869aad90065e60fc0a8d`).
  No numbered CIP (Canton Improvement Proposal) for CDS was found.
- The v0.3.0 GitHub Release attaches DARs and `SHA256SUMS`; release assets can change, so no hashes are cited.

## Decision Drivers

- A reader on the same CDS release reads our feed unchanged.
- No single party can publish, replace or withdraw the price; one absent
  member does not block a refresh (the committee quorum rule above).
- Reject stale, future-dated, non-positive, wrong-feed, replayed and
  spoofed prices (the price checks rule above), using the standard's own
  types.

## Considered Options

1. **`PublishedDataPoint` with `quote-1`, published through one
   `Committee` contract per feed that all members co-sign once.** (Chosen.)
2. **Per-round Propose-Accept** (A proposes, B accepts, feed signed by
   both plus the committee party). Rejected: signatories change every
   round, so replacing a round either needs its members (who can block)
   or one party (who can withdraw alone).
3. **Committee party as sole feed signatory.** Rejected: a sole signatory
   can archive its contract, so it could withdraw the price alone.
4. **Separate genesis choice plus a nonconsuming publish taking the
   previous feed.** Rejected: two code paths, and each publish must prove
   the previous feed is this committee's (option 1 stores it).
5. **Our `PriceFeed` interface plus an adapter** (two interfaces drift);
   **our own payload schema** (`valuesToQuote` reads only `quote-1`);
   **a copy of the CDS source** (different package id); **the pull path**
   (needs an off-ledger ECDSA key). All rejected for those reasons.

## Decision Outcome

Chosen: **1**, with **CDS v0.3.0** (`a6077d6d`) as the **Proposed** pin.
v0.2.0 readers cannot read a v0.3.0 feed; producer and readers upgrade
together. Fall back only as in Unknown 1.

### Quorum and authority (Proposed)

```mermaid
sequenceDiagram
  participant M as members M1, M2
  participant O as Observation contracts
  participant C as Committee and Feed (feedId)
  participant R as market choice
  M->>O: each creates Observation r
  M->>C: M2 submits Committee_Publish [obs1, obs2]
  C-->>C: archive feed r-1 and used obs, create feed r, recreate Committee
  R->>C: Feed_Read(actor) on the disclosed feed
```

Text version: two members create observations; any member or `oracle`
publishes, replacing feed r-1 with r; a market reads feed r.

- **Parties.** `oracle` is the feed's publishing party. In the demo every
  party, `oracle` included, is on the single sandbox participant; in
  production the lending spec's hosting plan puts `oracle` and the members in
  independent organizations. `oracle` has no price authority alone.
  Three members, all different.
- **`Committee`**, one per `feedId` (a convention: without contract keys
  nothing enforces it on-ledger), created once by Propose-Accept.
  Signatories: `oracle` and all members. `ensure`: members distinct, at
  least `quorum` of them, `oracle` not a member. Fields: `feedId`,
  `members`, `quorum = 2`, `observationWindow`, `maxDeviationPerRound`
  and Proposed `maxObservationSpread` (both required with no default;
  non-negative Decimal ratios, e.g. 0.10 means 10%);
  state `lastRound` (0 = not yet published), `lastPrice`, `currentFeed`.
- **`Observation`**: signatory the member; observers `oracle` and the
  other members; fields `feedId`, `round`, `price`, `observedAt`.
- **`Committee_Publish`** (consuming; controller `submitter`, a choice
  argument). Checks: `submitter` is `oracle` or a member; at least 2
  observations (all members while `lastRound = 0`); at most one per
  member, all from members; all for this `feedId` and round
  `lastRound + 1`; each `observedAt <= now` and `now - observedAt <=
  observationWindow`; each price `> 0`. The median is the middle value
  of the sorted used observation prices, or the midpoint of the two
  middle values when the count is even. Publish fails with
  `"observation spread exceeded"` when (max − min) of those prices
  exceeds `maxObservationSpread` times the median, even if the median
  is within `maxDeviationPerRound` of `lastPrice`. Unless `lastRound =
  0`, the median must also be within `maxDeviationPerRound` of
  `lastPrice`. Effects: archive the used observations and
  `currentFeed`, create the new `Feed`, recreate the Committee with
  `lastRound + 1` and `lastPrice` = the median.
- **Genesis** is the same choice while `lastRound = 0`: all members, like
  re-anchor (neither has a previous price to bound it), no deviation
  bound, but the spread bound still applies. It cannot run twice: the recreated Committee has `lastRound = 1`.
- **`Committee_Reanchor`** (consuming): the same checks and effects, but
  needs **all** members' observations and skips the deviation bound, not the spread bound.
- **`Feed`**: signatories `oracle` and all members; `ensure`: `members`
  distinct, `length members >= 2`, `oracle` not in `members`; fields `oracle`, `members`, `feedId`, `round`, `price`, `priceTime`,
  `publishedAt`. It implements `PublishedDataPoint` and has `Feed_Read`
  (nonconsuming, controller `actor`, returns the `Feed`).

**Why this holds under Daml authorization.** A Committee choice body has
the authority of `oracle` and all members, so it can archive member-signed
observations and the old feed and create the new one. `oracle` cannot
forge observations, and one member supplies at most one. Archiving a feed
or the Committee outside these choices needs every signatory. Any member or `oracle` can submit, so neither can stall; two suffice when a member is absent. Two publishes of one round consume one Committee; one wins.

**Accepted risks.** (a) The submitter picks which valid observations to
use, steering the median within the deviation bound; a choice cannot list
contracts it was not given, so "use all" is not enforceable on-ledger.
(b) Unused observations stay active until their member archives them (a sole signatory can); they cannot be reused, because the round moves on.
(c) **v0.2 demo risk:** a member absent during a move above `maxDeviationPerRound` freezes the feed,
blocking borrowing and liquidations until all members return (genesis
also needs all members); a permanently lost member means a permanent freeze,
since membership change needs everyone too. Fallback: Unknown 9.

### Field mapping and metadata (Proposed)

| Lending spec `PriceView` | CDS view | Rule |
|---|---|---|
| `provider` | `distributor` | `oracle` |
| `price` | `values["price"]`, `AVDecimal` | Median of the used observations (middle of the sorted values; midpoint of the two middle values when the count is even) |
| `publishedAt` | `publishedAt` | Ledger time of the publish |
| (new) | `values["priceTime"]`, `AVTime` | Oldest `observedAt` used |
| instrument pair | `values["feedId"]`, `AVText` | One feed id per pair |
| `round` | `Feed` field | Also in `metadata` |
| (none) | `schemaVersion` | Always `"quote-1"` |

`metadata` (informational; no check depends on it). The `canton-dx.example`
placeholder can stay; the real DNS prefix is an owner decision at implementation, not a merge blocker for this ADR:
`canton-dx.example/methodology` = `median-of-quorum`;
`canton-dx.example/quorum` = `2-of-3` (`3-of-3` for genesis or re-anchor);
`canton-dx.example/round` = the round; `canton-dx.example/members` =
comma-separated ids of the members whose observations were used.

### Read path and freshness (Proposed)

The market reads by **explicit disclosure** (the price-feed model above): the
borrower or operator attaches the current feed as a disclosed contract.
Readers are not observers; no contract keys are used. A price-dependent
market choice takes `feedCid : ContractId PublishedDataPoint`, and
exercises `Feed_Read` on `fromInterfaceContractId @Feed feedCid` with
`actor` = that choice's controller. The exercise fails for any other
template (Prelude: "may fail"; `spoofed_distributor_template`).
`fetchFromInterface` is not used: it is a fetch, which needs a feed
stakeholder among the authorizers. Other CDS readers keep using
`PublishedDataPoint_Fetch`. The market then checks (`now` = ledger time):

1. `feed.oracle == oracleProvider`, `feed.feedId ==` the market's feed id,
   and `sort feed.members ==` the market's `oracleMembers`. `Feed`'s
   signatories are `oracle` plus `members`, so only exactly those parties
   together can create it. With no contract keys, the trust anchor is the
   market's own config: `oracleMembers` sits in the venue-signed
   `MarketParams` (no update choice; `ensure` sorted and distinct) and is
   copied into each `Position`. A membership change means the venue
   re-pins; existing positions keep the old pin until migrated. This
   protects against a rogue `oracle` or member, not a rogue venue: the
   venue alone signs `Market` and `Position` and sets `oracleMembers`, which
   the lending spec already trusts it with.
2. `publishedAt <= now` and `priceTime <= publishedAt`.
3. `now - publishedAt <= maxQuoteAge` and `now - priceTime <=
   maxPriceAge` (replacing the single `maxStaleness` of the price-feed
   model).
4. `price > 0`, then the cumulative bound against the market's reference
   price (the deviation bounds rule above). After a feed re-anchor this reference needs resetting,
   or it keeps blocking (Unknown 9).

Deposit, repay, and zero-debt close need no price. A replayed round fails (archived).

**Who is informed, who sees.** Informees of the `Feed_Read` node:
`oracle`, the members and the actor; witnesses add the enclosing market
choice's informees (for example venue, borrower). Members learn who read
the price and when, never `Position` or `Treasury`.

### Worked example (`illustrative`, not executed)

Limits from the lending spec's illustrative risk parameters for Market B,
its volatile-collateral demo market (`maxStaleness` 2 minutes):
`maxQuoteAge` 2 min, `maxPriceAge` 3 min, `observationWindow` 30 s,
`maxDeviationPerRound` 10%. Round 41 price: 1.00. Round 42: M1 1.02 at
12:00:05Z, M2 1.04 at 12:00:20Z, M3 offline; M2 publishes at 12:00:30Z
(ages 25 s and 10 s, median 1.03, 3% move). Feed: `publishedAt`
12:00:30Z, `price` 1.03, `priceTime` 12:00:05Z, `feedId` `"COLL/LOAN"`.
A borrow at 12:02:30Z passes (quote age 120 s = limit; price age 145 s);
at 12:02:30.000001Z it fails "quote too stale".

### Consequences

- Readers on the same CDS release read the feed via
  `PublishedDataPoint_Fetch`; the demo market reads only our `Feed`
  template (for the authenticity check). A mistyped `feedId` or
  `oracleMembers` in market setup is a real risk (`wrong_feed_rejected`).
- **Proposed change to the lending spec's privacy model:** members become
  feed signatories (the spec has them on rounds only), so they are
  informees of every market read.
- **Maintainer follow-up** (out of scope): update the lending spec to
  match: its Daml model (`MarketParams` gains `oracleMembers`), its
  deviation bounds and price checks rules, its privacy model, and its
  named tests for stale prices, oracle quorum and the wrong instrument
  pair (`stale_price_blocks_risk`, `oracle_quorum`,
  `wrong_instrument_pair_rejected`).
- CDS DARs become data-dependencies (maintainer approval; none committed).

### Unknowns (not verified)

1. **CDS release.** The Proposed pin stays v0.3.0 (`a6077d6d`). Fall back
   to v0.2.0 only if SDK 3.7.4 cannot build v0.3.0. Adding those DARs later
   is a new dependency (it needs maintainer approval) and is not required to merge this design ADR.
2–3. Prefer decoding `quote-1` locally first, so the codecs package
   and its alpha-crypto built-ins (`CDS:README.md:46`) are not a v0.2
   requirement unless we later need its verify functions. Whether SDK
   3.7.4 builds the v0.3.0 DARs (SDK 3.4.11, LF 2.1) remains open.
4. Settled with maintainers: the example package will go under `daml/` at implementation
   (that tree is maintainer-owned). How the DARs reach CI is part of the same approval, not a merge blocker for this ADR.
5. **Closed.** A two-observation midpoint needs a Proposed `maxObservationSpread` (see `Committee_Publish`).
6. **Accepted** for the v0.2 demo: membership is fixed; the venue re-pins; existing positions keep the old pin until migrated.
7. **Narrowed.** `Feed_Read` is nonconsuming, so a market read is
   expected as an `ExercisedEvent` on a ledger-effects paged read
   (`TRANSACTION_SHAPE_LEDGER_EFFECTS` in SDK 3.7.4
   `transaction_filter.proto`:141-153). Left: confirm on SDK 3.7.4 (step 4).
8. **Accepted residual risk:** package *name* is not authenticated; the
   operator must vet only the reviewed versions. Script cannot test vetting.
9. **Freeze fallback and market reset** (candidate, not designed): a
   time-delayed 2-of-3 re-anchor after a set stale period, and how the
   market's reference price is reset after a re-anchor. Owner decision
   pending when that work is scheduled; not a merge blocker for this ADR.

### v0.2 implementation and test plan (Planned)

1. Maintainers agree the CDS release and how its DARs enter CI.
2. Add one small example package (Unknown 4) with the templates above.
3. Daml Script tests. F = the submission must fail. "Direct feed" = a
   `Feed` created in the test by all its signatories, to reach reader checks.

| Test | Setup | Expect |
|---|---|---|
| `oracle_quorum` / `absent_member_refresh` | one member's observation; `oracle` with none; M1 + M2 with M3 offline | F; F; pass |
| `observer_of_observation_cannot_publish_alone` / `member_double_observation` | `oracle` + one member's observation; one member's two observations | F |
| `committee_ensure` | duplicate member; one member; `oracle` as a member (Committee and `Feed`) | F |
| `non_member_submitter` | outsider holds a disclosed Committee and submits | F |
| `mixed_rounds` / `wrong_feed_observation` / `future_observed_at` / `outside_window` | rounds r and r+1; other `feedId`; `observedAt > now`; older than 30 s | F |
| `genesis_requires_quorum` / `second_genesis` | `oracle` alone; one member; two; three; then round 1 again | F; F; F; pass; F |
| `duplicate_round` / `one_active_feed` | second publish of round r; count feeds | F; exactly 1 |
| `replayed_round_rejected` / `single_party_withdraw` | archived feed disclosed; `Archive` of feed or Committee by one party | F |
| `stale_observation_unusable` | unused round-r observation in round r+1; member archives it | F; pass |
| `subset_selection_documented` | 1.00, 1.05, 1.10; submit top two | pass at 1.075 |
| `non_positive_price` / `deviation_round` | price 0 and -1; an 11% move | F |
| `deviation_freeze_recovery` / `reanchor_requires_quorum` | 15% move: publish; re-anchor by two members, by one party, by all; publish | F; F; F; pass; pass |
| `reanchor_beyond_market_window` | 30% move re-anchored; market read before reference reset | F |
| `deviation_window` | cumulative bound at the market | F |
| `median_two_and_three` | 1.02, 1.04; plus 1.10 | 1.03; 1.04 |
| `spread_wide_midpoint_rejected` | lastPrice 1.00, `maxDeviationPerRound` 10%, used 0.90 and 1.10, observed spread 0.20, bound 0.10 | F (`"observation spread exceeded"`) |
| `spread_at_bound_passes` | same prices, bound 0.20 | pass |
| `genesis_spread_rejected` | genesis, used 0.90, 1.00, 1.10, observed spread 0.20, bound 0.10 | F (`"observation spread exceeded"`) |
| `reanchor_spread_rejected` | re-anchor (skips deviation only), used 0.90, 1.00, 1.10, observed spread 0.20, bound 0.10 | F (`"observation spread exceeded"`) |
| `future_published_at` / `price_time_after_published` / `wrong_schema_rejected` | direct feed; schema not `quote-1` | F |
| `quote_age_boundary` / `price_age_boundary` | age = limit; limit + 1 µs | pass; F |
| `stale_allows_deposit_repay` | stale feed: deposit, repay | pass |
| `wrong_feed_rejected` (was `wrong_instrument_pair_rejected`) | other `feedId` | F |
| `untrusted_distributor_rejected` | real `Feed` of another `oracle` | F |
| `spoofed_distributor_template` | other template, view `distributor = oracle` | F (template check; vetting not testable in Script) |
| `sockpuppet_committee` / `forged_feed_self_chosen_members` / `members_order_independent` | same `oracle` and `feedId`: no members; other members; pinned members in another order | F at create; F at the market; pass |
| `undisclosed_party_cannot_fetch` / `actor_not_submitter` / `plain_fetch_by_disclosure` | no disclosure; `actor` not a submitter; plain `fetch` of a disclosed feed | F |
| `cds_reader_reads_feed` / `liquidate_actor_operator` | test reader via `PublishedDataPoint_Fetch`; liquidate with `actor` = operator | pass |

4. A cdx scenario for one borrow and one liquidation: informees of each
   `Feed_Read` node exactly `oracle`, the members and the actor; witnesses
   add the enclosing choice's informees; members' observed reads contain
   no `Position` or `Treasury` event (the oracle privacy rule above); observed = derived. On SDK 3.7.4, confirm each market `Feed_Read` appears as an `ExercisedEvent` on a ledger-effects paged read.

### Confirmation

This ADR moves from Proposed to Accepted when: (a) every step 3 test
passes in CI on SDK 3.7.4; (b) the step 4 scenario passes with observed
and derived results agreeing (`inconclusive` fails); (c) the maintainers have approved the CDS dependency and chosen its release.
