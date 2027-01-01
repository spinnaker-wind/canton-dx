// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/derive"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
	"github.com/spinnaker-wind/canton-dx/internal/prepared"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/selector"
)

// PartyLister lists all party IDs currently known to one participant.
// *ledger.Client implements it via ListKnownParties.
type PartyLister interface {
	ListKnownParties(ctx context.Context) ([]string, error)
}

// ParticipantDeps holds the per-participant seams for one local Canton
// participant in a multi-participant scenario (Scenario.Participants).
// Every participant declared in Scenario.Participants must have a
// non-nil entry in Deps.Participants keyed by Participant.Name.
type ParticipantDeps struct {
	// Ledger allocates parties hosted on this participant and submits
	// commands whose actAs parties are hosted here.
	Ledger Ledger
	// Uploader uploads DARs to this participant (required when DARs or
	// DARData are set).
	Uploader DARUploader
	// End reads this participant's local ledger end offset.
	End LedgerEnder
	// Observer reads per-party views on this participant.
	Observer Observer
	// Preparer prepares commands on this participant before submit (optional).
	Preparer Preparer
	// KnownParties lists known party IDs on this participant for topology
	// convergence checks after allocation (optional).
	KnownParties PartyLister
}

// Multi-participant synchronization timing knobs. Tests override these to
// keep unit tests fast without changing production defaults.
var (
	// mpTopologyTimeout bounds waiting for every participant to observe
	// all allocated party-to-participant topology mappings.
	mpTopologyTimeout = 30 * time.Second
	// mpTopologyPoll is the polling interval for topology convergence.
	mpTopologyPoll = 100 * time.Millisecond
	// mpWitnessTimeout bounds waiting for every non-submitting participant
	// to index the committed update, including participants with no derived
	// witness, because a divulgence to a non-stakeholder can arrive late.
	mpWitnessTimeout = 5 * time.Second
	// mpWitnessPoll is the polling interval for non-submitting participant indexing.
	mpWitnessPoll = 50 * time.Millisecond
)

// runMultiParticipant executes a scenario with len(sc.Participants) > 0
// across multiple distinct local Canton participants. It is called by
// RunWith only when sc.Participants is non-empty, leaving the single-
// participant path and its golden reports byte-identical.
func runMultiParticipant(ctx context.Context, sc Scenario, deps Deps) (*Report, error) {
	if err := checkScenario(sc); err != nil {
		return nil, err
	}
	userID, err := checkMultiParticipantDeps(sc, deps)
	if err != nil {
		return nil, err
	}
	timeout := deps.Timeout
	if timeout == 0 {
		timeout = DefaultRunTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Build party -> participant name map and participant order.
	partyToPart := make(map[string]string, len(sc.Parties))
	partOrder := make([]string, 0, len(sc.Participants))
	for _, p := range sc.Participants {
		partOrder = append(partOrder, p.Name)
		for _, party := range p.Parties {
			partyToPart[party] = p.Name
		}
	}

	// Upload every DAR to every participant so all participants vet the
	// packages before any party allocation or cross-participant submit.
	if err := uploadMultiParticipantDARs(ctx, sc, deps, partOrder); err != nil {
		return nil, err
	}

	// Allocate each scenario party on its assigned participant.
	run, err := parties.NewRun()
	if err != nil {
		return nil, err
	}
	pmap := parties.NewMap()
	docParties := make(map[string]string, len(sc.Parties))
	allIDs := make([]string, 0, len(sc.Parties))
	partPartyIDs := make(map[string][]string, len(sc.Participants))
	for _, name := range sc.Parties {
		pName := partyToPart[name]
		pDeps := deps.Participants[pName]
		pid, aerr := parties.Allocate(ctx, pDeps.Ledger, run, pmap, name)
		if aerr != nil {
			return nil, fmt.Errorf("runner: participant %q: %w", sanitize.String(pName), aerr)
		}
		docParties[name] = pid
		allIDs = append(allIDs, pid)
		partPartyIDs[pName] = append(partPartyIDs[pName], pid)
	}

	// Wait for party-to-participant topology convergence across all
	// participants before submitting any cross-participant command.
	if err := waitTopologyConvergence(ctx, deps.Participants, partOrder, allIDs); err != nil {
		return nil, err
	}

	// Provision each participant's observer with only the parties hosted
	// on that participant.
	for _, pName := range partOrder {
		pDeps := deps.Participants[pName]
		if pDeps.Observer != nil {
			if err := pDeps.Observer.Provision(ctx, deps.AdminUserID, partPartyIDs[pName]); err != nil {
				return nil, fmt.Errorf("runner: participant %q observe provision: %w", sanitize.String(pName), err)
			}
		}
	}

	meta := defaultMultiParticipantMeta(deps.Meta)
	store := selector.NewStore()
	rep := &Report{
		Suite: junit.Suite{Name: sc.Name, PreserveOrder: true},
		Document: artifact.Report{
			Schema:      artifact.SchemaV1,
			Sensitivity: artifact.SensitivityCrossParty,
			Meta:        meta,
			Parties:     docParties,
			Steps:       []artifact.Step{},
			Assertions:  []artifact.Assertion{},
		},
	}
	dc := newDisclosure(sc.Steps)

	// Track the primary participant's read window for Meta.ReadInterval.
	primaryName := partOrder[0]
	var win readWindow
	var lastObserved bool

	for i, st := range sc.Steps {
		lastObserved = false
		beforeByPart := make(map[string]int64, len(partOrder))
		anyObserver := false
		for _, pName := range partOrder {
			pDeps := deps.Participants[pName]
			if pDeps.Observer == nil {
				continue
			}
			anyObserver = true
			b, rerr := readLedgerEnd(ctx, pDeps.End)
			if rerr != nil {
				appendSkippedSteps(rep, sc.Steps[i:])
				appendLedgerEndFailure(rep, sc.Name, rerr)
				return rep, nil
			}
			beforeByPart[pName] = b
			if pName == primaryName {
				win.noteBefore(b)
			}
		}

		hostName := partyToPart[st.ActAs[0]]
		hostDeps := deps.Participants[hostName]
		out, err := runStep(ctx, hostDeps.Ledger, hostDeps.Preparer, run.ID(), userID, pmap, store, dc, st)
		if err != nil {
			return nil, err
		}
		rep.Steps = append(rep.Steps, out)

		status, outcome, reason := evalStepExpectation(st, out)
		interrupted := !out.Committed && (out.interrupted || ctx.Err() != nil)
		if interrupted {
			outcome, reason = exitcode.OutcomeInconclusive, nonEmptyReason(out.Reason, "run interrupted")
		}
		hard := !out.Committed && !out.rejected && !interrupted
		if hard {
			outcome, reason = exitcode.OutcomeFail, nonEmptyReason(out.Reason, "step failed")
		}

		var obs *artifact.Observed
		var inc *InconclusiveError
		caseOutcome, caseReason := outcome, reason
		var projs []Projection

		if anyObserver && out.Committed {
			var primaryAfter int64
			witnessHosts, witnessesKnown := witnessHostingParticipants(out.prep, partPartyIDs)
			obs, projs, primaryAfter, err = observeMultiParticipantStep(
				ctx, deps.Participants, partOrder, primaryName, hostName,
				beforeByPart, partPartyIDs, witnessHosts, witnessesKnown,
			)
			if errors.As(err, &inc) && outcome == exitcode.OutcomePass {
				caseOutcome, caseReason = exitcode.OutcomeInconclusive, clip(sanitize.String(inc.Reason))
			} else if inc == nil && err != nil {
				return nil, err
			}
			if err == nil {
				win.noteAfter(primaryAfter)
				lastObserved = true
			}
		}

		rec := StepRecord{
			ID: st.ID, Committed: out.Committed, UpdateID: out.UpdateID,
			Rejected: out.rejected, RejectCode: out.rejectCode,
			Events: out.events, Projections: projs, Prepare: out.prep,
		}
		if inc != nil {
			rec.ObserveErr = inc
		}
		rep.Records = append(rep.Records, rec)
		rep.Suite.Cases = append(rep.Suite.Cases, junit.Case{
			Name: st.ID, Classname: sc.Name, Outcome: caseOutcome, Reason: caseReason,
		})
		rep.Document.Steps = append(rep.Document.Steps, artifact.Step{
			ID: st.ID, Status: status, UpdateID: out.UpdateID,
			Observed: obs, Diff: stepDiff(out, projs),
		})
		rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{
			ID: st.ID + ".fails", Outcome: string(outcome), Reason: reason,
		})
		if inc != nil {
			rep.Document.Assertions = append(rep.Document.Assertions, artifact.Assertion{
				ID: st.ID + ".observe", Outcome: string(exitcode.OutcomeInconclusive), Reason: clip(sanitize.String(inc.Reason)),
				Evidence: map[string]any{
					"party":  sanitize.String(inc.Party),
					"cause":  sanitize.String(inc.Cause),
					"detail": clip(sanitize.String(inc.Detail)),
				},
			})
		}
		if hard || interrupted || inc != nil || shouldStopAfterStep(st, out) {
			appendSkippedSteps(rep, sc.Steps[i+1:])
			break
		}
	}

	// Complete Meta.ReadInterval using the primary participant's ledger end.
	primaryDeps := deps.Participants[primaryName]
	if primaryDeps.Observer != nil && win.haveBefore {
		if !lastObserved {
			after, rerr := readLedgerEnd(ctx, primaryDeps.End)
			if rerr != nil {
				appendLedgerEndFailure(rep, sc.Name, rerr)
				return rep, nil
			}
			win.noteAfter(after)
		}
		if err := win.assign(&rep.Document.Meta); err != nil {
			appendLedgerEndFailure(rep, sc.Name, err)
		}
	}
	return rep, nil
}

// defaultMultiParticipantMeta populates Report v1 defaults for Tier T3
// multi-participant runs while preserving any caller-supplied overrides.
func defaultMultiParticipantMeta(override artifact.Meta) artifact.Meta {
	meta := override
	if meta.Backend == "" {
		meta.Backend = "sandbox-multi-participant"
	}
	if meta.Tier == "" {
		meta.Tier = "T3"
	}
	return defaultMeta(meta)
}

// checkMultiParticipantDeps validates Deps for a multi-participant run
// before any ledger call (Fail closed).
func checkMultiParticipantDeps(sc Scenario, deps Deps) (string, error) {
	switch {
	case len(sc.DARs) > 0 && len(sc.DARData) > 0:
		return "", errors.New("runner: DARData and DARs cannot both be set")
	case deps.AdminUserID == "":
		return "", errors.New("runner: an admin user id is required")
	case deps.Timeout < 0:
		return "", errors.New("runner: timeout must not be negative")
	}
	if err := checkDARLimits(sc); err != nil {
		return "", err
	}
	if len(deps.Participants) == 0 {
		return "", errors.New("runner: Deps.Participants is required for a multi-participant scenario")
	}
	needDARs := len(sc.DARs) > 0 || len(sc.DARData) > 0
	for _, p := range sc.Participants {
		pd, ok := deps.Participants[p.Name]
		if !ok {
			return "", fmt.Errorf("runner: missing Deps.Participants entry for %q", sanitize.String(p.Name))
		}
		if pd.Ledger == nil || isTypedNil(pd.Ledger) {
			return "", fmt.Errorf("runner: participant %q ledger is required", sanitize.String(p.Name))
		}
		for _, seam := range []any{pd.Uploader, pd.End, pd.Observer, pd.Preparer, pd.KnownParties} {
			if seam != nil && isTypedNil(seam) {
				return "", fmt.Errorf("runner: participant %q holds a nil pointer seam", sanitize.String(p.Name))
			}
		}
		if needDARs && pd.Uploader == nil {
			return "", fmt.Errorf("runner: participant %q DAR uploader is required", sanitize.String(p.Name))
		}
		if pd.Observer != nil && pd.End == nil {
			return "", fmt.Errorf("runner: participant %q observe needs a ledger end reader", sanitize.String(p.Name))
		}
	}
	if deps.ActingUserID != "" {
		return deps.ActingUserID, nil
	}
	if authConfigured(deps) {
		return "", errors.New("runner: an acting user id is required when auth is configured")
	}
	return ledger.DefaultUserID, nil
}

// uploadMultiParticipantDARs reads (if path-based) and uploads every DAR
// to every participant in declared order.
func uploadMultiParticipantDARs(ctx context.Context, sc Scenario, deps Deps, partOrder []string) error {
	var bufs [][]byte
	if len(sc.DARData) > 0 {
		bufs = sc.DARData
	} else if len(sc.DARs) > 0 {
		if deps.Workspace == "" {
			return errors.New("runner: workspace is required to read DAR paths")
		}
		var total int64
		bufs = make([][]byte, 0, len(sc.DARs))
		for _, ref := range sc.DARs {
			rem := int64(MaxDARAggregateBytes) - total
			capBytes := int64(MaxDARBytes)
			if rem < capBytes {
				capBytes = rem
			}
			dar, err := safeio.ReadFile(deps.Workspace, ref, capBytes)
			if err != nil {
				return fmt.Errorf("runner: DAR %q: %w", clip(sanitize.String(ref)), err)
			}
			total += int64(len(dar))
			bufs = append(bufs, dar)
		}
	}
	for _, pName := range partOrder {
		up := deps.Participants[pName].Uploader
		for i, dar := range bufs {
			if err := up.UploadDAR(ctx, dar); err != nil {
				return fmt.Errorf("runner: participant %q DAR[%d]: %w", sanitize.String(pName), i, err)
			}
		}
	}
	return nil
}

// waitTopologyConvergence polls ListKnownParties on every participant that
// provides a KnownParties seam until every allocated scenario party ID is
// visible on every participant, or fails closed on timeout/error.
func waitTopologyConvergence(ctx context.Context, parts map[string]ParticipantDeps, partOrder, allIDs []string) error {
	if len(allIDs) == 0 {
		return nil
	}
	var listers []string
	for _, pName := range partOrder {
		if parts[pName].KnownParties != nil {
			listers = append(listers, pName)
		}
	}
	if len(listers) == 0 {
		return nil
	}
	deadline := time.NewTimer(mpTopologyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(mpTopologyPoll)
	defer tick.Stop()

	for {
		converged := true
		for _, pName := range listers {
			known, err := parts[pName].KnownParties.ListKnownParties(ctx)
			if err != nil {
				return fmt.Errorf("runner: participant %q list known parties: %w", sanitize.String(pName), err)
			}
			knownSet := make(map[string]bool, len(known))
			for _, id := range known {
				knownSet[id] = true
			}
			for _, want := range allIDs {
				if !knownSet[want] {
					converged = false
					break
				}
			}
			if !converged {
				break
			}
		}
		if converged {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("runner: party topology convergence canceled: %w", ctx.Err())
		case <-deadline.C:
			return fmt.Errorf("runner: party topology did not converge across %d participants within %s", len(listers), mpTopologyTimeout)
		case <-tick.C:
		}
	}
}

// observeMultiParticipantStep synchronizes non-submitting participants,
// reads each participant's (before[p], after[p]] window through its own
// Observer, and merges the per-party projections into one Observed map.
func observeMultiParticipantStep(
	ctx context.Context,
	parts map[string]ParticipantDeps,
	partOrder []string,
	primaryName, hostName string,
	beforeByPart map[string]int64,
	partPartyIDs map[string][]string,
	witnessHosts map[string]bool,
	witnessesKnown bool,
) (*artifact.Observed, []Projection, int64, error) {
	obs := &artifact.Observed{ByParty: make(map[string]artifact.PartyObservation)}
	var allProjs []Projection
	var primaryAfter int64

	for _, pName := range partOrder {
		pDeps := parts[pName]
		if pDeps.Observer == nil {
			continue
		}
		before := beforeByPart[pName]
		var after int64
		var err error

		if pName == hostName {
			after, err = readLedgerEnd(ctx, pDeps.End)
		} else {
			// Wait on every non-submitting participant, not only one that
			// hosts a derived witness. A late divulgence to a
			// non-stakeholder (Carol in the privacy example) would
			// otherwise be read before it is indexed, and not_visible
			// could pass falsely.
			after, err = syncNonSubmittingParticipant(ctx, pDeps.End, before)
		}
		if err != nil {
			return nil, nil, 0, err
		}
		if pName == primaryName {
			primaryAfter = after
		}

		var projs []Projection
		if pName != hostName && after == before {
			// An unchanged ledger end is a complete empty read only when
			// this participant hosts none of the submitted transaction's
			// witnesses. See emptyReadAllowed.
			if !emptyReadAllowed(witnessesKnown, witnessHosts[pName]) {
				party := ""
				if ids := partPartyIDs[pName]; len(ids) > 0 {
					party = ids[0]
				}
				detail := "ledger end did not advance and the participant may host a transaction witness"
				if !witnessesKnown {
					detail = "ledger end did not advance and the submitted transaction's witness set is unknown"
				} else if witnessHosts[pName] {
					detail = "participant hosts a transaction witness and its ledger end did not advance within the witness timeout"
				}
				err = &InconclusiveError{
					Reason: "INCOMPLETE-READ",
					Party:  party,
					Cause:  "not_reached_after",
					Detail: detail,
				}
			} else if empty, ok := pDeps.Observer.(interface {
				ObserveEmpty(context.Context) ([]Projection, error)
			}); ok {
				// Guarantee relied on: a Canton participant records a
				// committed transaction only when it hosts at least one
				// witness of that transaction. The witness set is taken
				// from the prepared transaction (stakeholders, informees,
				// and parties that witness a node through an ancestor),
				// then mapped through the scenario party-to-participant
				// assignment. It is not taken from the expected
				// assertions. If that set names no party hosted here,
				// this step added no update for this participant to
				// index, so an unchanged end after the existing witness
				// wait is a complete read with no events.
				//
				// A stronger catch-up proof is not available: ledger
				// offsets are local to each participant, and the submit
				// response carries no completion offset, so this
				// participant's end cannot be compared with the
				// submission's completion offset.
				//
				// The empty read still runs the observer rights guard.
				// Observers that cannot produce a complete empty read
				// fall through to Observe, which rejects the empty
				// window. An empty read is never a pass by default: a
				// visible expectation still fails when no event is
				// present.
				projs, err = empty.ObserveEmpty(ctx)
			} else {
				projs, err = pDeps.Observer.Observe(ctx, before, after)
			}
		} else {
			projs, err = pDeps.Observer.Observe(ctx, before, after)
		}
		if err != nil {
			var inc *InconclusiveError
			if errors.As(err, &inc) && inc != nil {
				cp := *inc
				cp.Detail = fmt.Sprintf("participant %s offsets before=%d after=%d cause=%s: %s", sanitize.String(pName), before, after, sanitize.String(inc.Cause), inc.Detail)
				return nil, nil, 0, &cp
			}
			return nil, nil, 0, fmt.Errorf("participant %s offsets before=%d after=%d: %w", sanitize.String(pName), before, after, err)
		}
		expectedIDs := partPartyIDs[pName]
		for _, p := range projs {
			if _, dup := obs.ByParty[p.Party]; dup || !slices.Contains(expectedIDs, p.Party) {
				return nil, nil, 0, &InconclusiveError{
					Reason: wrongPartyReason,
					Party:  p.Party,
					Detail: "projection for an unprovisioned, wrong-participant, or repeated party",
				}
			}
			po := artifact.PartyObservation{Offset: formatOffset(after)}
			for _, ev := range p.Events {
				var body any
				if err := json.Unmarshal(ev.Body, &body); err != nil {
					return nil, nil, 0, fmt.Errorf("runner: event body for %q: %w", sanitize.String(p.Party), err)
				}
				po.Events = append(po.Events, body)
			}
			obs.ByParty[p.Party] = po
			allProjs = append(allProjs, p)
		}
	}
	return obs, allProjs, primaryAfter, nil
}

// syncNonSubmittingParticipant reads a non-submitting participant's
// ledger end after a committed step. It polls until LedgerEnd > before
// or mpWitnessTimeout expires, for every non-submitting participant.
// A participant that hosts no derived witness is included, because a
// divulgence to a non-stakeholder can still arrive and must be observed
// before not_visible is evaluated. If the timeout expires, the latest
// offset is returned rather than silently dropping the read.
func syncNonSubmittingParticipant(ctx context.Context, end LedgerEnder, before int64) (int64, error) {
	deadline := time.NewTimer(mpWitnessTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(mpWitnessPoll)
	defer tick.Stop()
	for {
		after, err := readLedgerEnd(ctx, end)
		if err != nil {
			return 0, err
		}
		if after > before {
			return after, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-deadline.C:
			// Return the latest offset rather than silently dropping; if
			// an expected event is missing, the visible assertion fails.
			return readLedgerEnd(ctx, end)
		case <-tick.C:
		}
	}
}

// emptyReadAllowed reports whether an unchanged ledger end on a
// non-submitting participant may be recorded as a complete read with no
// events. It is allowed only when the witness set is known and this
// participant hosts none of those witnesses. Otherwise an unchanged end
// can mean the participant has not caught up, and the read must stay
// inconclusive.
func emptyReadAllowed(witnessesKnown, hostsWitness bool) bool {
	return witnessesKnown && !hostsWitness
}

// witnessHostingParticipants returns the participants that host at least
// one witness of the prepared transaction, and whether that set is known.
// Witnesses are the derive engine's transaction witnesses: stakeholders
// and informees of every node, plus parties that witness a node through
// an ancestor. The mapping is the allocated ledger party id to the
// participant that hosts it. Expected assertions are not consulted.
//
// known is false when there is no prepared tree, the tree cannot be
// derived, the derived witness set is empty, a witness party is not
// hosted by any declared participant, or any committed node is still an
// undecided contract-key node (CaseKeyLookup, C-07: a positive or
// non-exhaustive query_by_key, or a keyed Fetch or Exercise whose key
// maintainers are missing or not a subset of its signatories). The
// derived witnesses of such a node may be incomplete, so the witness
// set of the whole transaction is treated as unknown.
// Callers must then refuse an unchanged non-submitting ledger end.
func witnessHostingParticipants(prep *PrepareResult, partPartyIDs map[string][]string) (map[string]bool, bool) {
	hosts := map[string]bool{}
	if prep == nil || prep.Tree == nil {
		return hosts, false
	}
	tx, ok := preparedDeriveTx(prep.Tree)
	if !ok {
		return hosts, false
	}
	res, err := derive.Derive(tx)
	if err != nil || len(res.Witnesses) == 0 {
		return hosts, false
	}
	for _, nr := range res.Nodes {
		if slices.Contains(nr.Unverified, derive.CaseKeyLookup) {
			return map[string]bool{}, false
		}
	}
	partyHost := map[string]string{}
	for pName, ids := range partPartyIDs {
		for _, id := range ids {
			partyHost[id] = pName
		}
	}
	for _, w := range res.Witnesses {
		pName, ok := partyHost[w]
		if !ok {
			return map[string]bool{}, false
		}
		hosts[pName] = true
	}
	return hosts, true
}

// preparedDeriveTx converts a decoded prepared transaction into the
// derive engine's input, using declared party fields only. Nodes inside
// a rollback are omitted: a rolled-back subtree is not a committed
// effect and informs nobody of one.
func preparedDeriveTx(t *prepared.Tree) (derive.Tx, bool) {
	if t == nil {
		return derive.Tx{}, false
	}
	var conv func(n *prepared.Node) (derive.Node, bool)
	conv = func(n *prepared.Node) (derive.Node, bool) {
		if n == nil || n.InRollback {
			return derive.Node{}, false
		}
		d := derive.Node{ID: n.ID}
		switch n.Kind {
		case "create":
			d.Kind = derive.KindCreate
			d.Signatories = append([]string(nil), n.Signatories...)
			d.Observers = observersMinusSignatories(n)
		case "exercise":
			d.Kind = derive.KindExercise
			d.Signatories = append([]string(nil), n.Signatories...)
			d.Observers = observersMinusSignatories(n)
			d.Actors = append([]string(nil), n.ActingParties...)
			d.ChoiceObservers = append([]string(nil), n.ChoiceObservers...)
			d.Consuming = n.Consuming
			d.Interface = n.InterfaceID != ""
			d.KeyMaintainers = append([]string(nil), n.KeyMaintainers...)
			d.ByKey = n.ByKey
		case "fetch":
			d.Kind = derive.KindFetch
			d.Signatories = append([]string(nil), n.Signatories...)
			d.Observers = observersMinusSignatories(n)
			d.Actors = append([]string(nil), n.ActingParties...)
			d.KeyMaintainers = append([]string(nil), n.KeyMaintainers...)
			d.ByKey = n.ByKey
		case "query_by_key":
			d.Kind = derive.KindLookupByKey
			d.KeyMaintainers = append([]string(nil), n.KeyMaintainers...)
			d.LookupExhaustive = n.QueryExhaustive
			d.LookupFound = n.QueryFound
		case "rollback":
			d.Kind = derive.KindRollback
		default:
			return derive.Node{}, false
		}
		for _, ch := range n.Children {
			c, ok := conv(ch)
			if !ok {
				if ch != nil && ch.InRollback {
					continue
				}
				if d.Kind == derive.KindRollback {
					continue
				}
				return derive.Node{}, false
			}
			d.Children = append(d.Children, c)
		}
		return d, true
	}
	var tx derive.Tx
	for _, r := range t.Roots {
		n, ok := conv(r)
		if !ok {
			return derive.Tx{}, false
		}
		tx.Roots = append(tx.Roots, n)
	}
	if len(tx.Roots) == 0 {
		return derive.Tx{}, false
	}
	return tx, true
}

func observersMinusSignatories(n *prepared.Node) []string {
	var out []string
	for _, p := range n.Stakeholders {
		if !slices.Contains(n.Signatories, p) {
			out = append(out, p)
		}
	}
	return out
}
