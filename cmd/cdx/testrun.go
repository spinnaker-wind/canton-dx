// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/artifact"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/junit"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/observe"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/sarif"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// defaultBuildTimeout bounds "dpm build" for one cdx test run.
const defaultBuildTimeout = 10 * time.Minute

// Closing text for runTest errors.
const (
	nextNoLoaderBug    = "This is a bug in cdx."
	msgSandboxStopped  = "the sandbox stopped before the scenario finished"
	nextEndPeriod      = "."
	nextAddStep        = "Add at least one step to the scenario file."
	nextCheckDAR       = "Check the DAR path in the scenario file; if the DAR belongs to another package, build that package first."
	nextRemoveStepUser = "Remove the user from that step in the scenario file."

	msgBuildCanceledEarly = "dpm build was canceled before it started"
	msgBuildStartTimeout  = "dpm build did not start before the time limit"
	nextDPMExecutable     = "Check that dpm is executable, or set CDX_DPM to a working dpm."
	nextRealPath          = "Run cdx test on the scenario's real path."
)

// testPipeline is what runTest calls for each step. Production uses
// osTestPipeline with a real loader; tests replace each field.
type testPipeline struct {
	// loader parses the scenario file. osTestPipeline sets it to
	// scenario.YAMLLoader; a nil loader makes runTest exit 10, which
	// tests use to pin that failure.
	loader scenario.Loader
	// dpm finds and probes dpm (resolveDPM).
	dpm dpmEnv
	// build runs "dpm build" (lifecycle.Build).
	build func(context.Context, lifecycle.Config) error
	// boot runs body against a fresh sandbox (lifecycle.Run).
	boot func(context.Context, lifecycle.Config, func(context.Context, *lifecycle.Env) error) error
	// run runs the scenario (runner.RunWith).
	run func(context.Context, runner.Ledger, runner.Scenario, runner.Deps) (*runner.Report, error)
	// observe builds the runner's per-party observe seams (Observer
	// and LedgerEnder) from the booted sandbox; osTestPipeline sets it
	// to sandboxObserver (testobserve.go). A nil value runs without
	// observation, so steps[i].observed stays empty: the in-memory
	// test pipelines use that, and production never does. An error
	// from it stops the run before any step, as exit 2.
	observe func(*lifecycle.Env) (runner.Observer, runner.LedgerEnder, error)
	// prepare builds the runner's per-step prepare seam from the booted
	// sandbox (M3 S10, issue #313; testprepare.go). osTestPipeline sets
	// it to sandboxPreparerOf, so every step of a production run is
	// prepared right before its submit and its steps[].derived is built
	// from the decoded prepared transaction (testevaluate.go). A nil
	// value, or a nil Preparer, runs without prepare: the in-memory test
	// pipelines use that, and production never does
	// (TestOSPipelineSetsPreparer).
	prepare func(*lifecycle.Env) runner.Preparer
	// buildTimeout is the deadline given to build.
	buildTimeout time.Duration
	// reportPath is the file the normalized report is written to after
	// a run that produced one. Empty means no report file. It comes
	// only from the operator's --report flag, never from the scenario.
	reportPath string
	// junitPath is the file the JUnit XML is written to after a run that
	// produced a report. Empty means no JUnit file. It comes only from
	// the operator's --junit flag (testjunit.go).
	junitPath string
	// writeJUnit writes the suite to junitPath. A nil value means
	// junit.WriteFile; tests replace it.
	writeJUnit func(path string, s junit.Suite) error
	// sarifPath is the file the SARIF 2.1.0 log is written to after a
	// run that produced a report. Empty means no SARIF file. It comes
	// only from the operator's --sarif flag (testsarif.go).
	sarifPath string
	// writeSarif writes the SARIF log to sarifPath. A nil value means
	// sarif.WriteFile; tests replace it.
	writeSarif func(path string, r artifact.Report, scenarioPath string) error
	// githubAnnotations, when true, prints escaped GitHub Actions
	// workflow-command annotations (::error / ::warning) to stderr for
	// failed or inconclusive assertions and teardown failures.
	githubAnnotations bool
	// writeReport writes the normalized report to reportPath. A nil
	// value means artifact.WriteNormalizedFile; tests replace it.
	writeReport func(path string, r artifact.Report) error
	// goldenPath is the committed normalized golden the run's report
	// is compared with, byte for byte (testgolden.go). Empty means no
	// compare. Like reportPath, it comes only from the operator's
	// --golden flag, never from the scenario file.
	goldenPath string
	// matrix, when set, switches the run to "cdx matrix" (matrixcmd.go):
	// after the run the visibility matrix is printed instead of the
	// assertions being evaluated. Nil for "cdx test".
	matrix *matrixOpts
}

// osTestPipeline is the production pipeline: the strict YAML loader,
// the real dpm, build, sandbox and runner, the per-party observer, and
// the safeio report writer.
var osTestPipeline = testPipeline{loader: scenario.YAMLLoader{}, dpm: osDPMEnv, build: lifecycle.Build, boot: lifecycle.Run, run: runner.RunWith,
	observe: sandboxObserver, prepare: sandboxPreparerOf, buildTimeout: defaultBuildTimeout, writeReport: artifact.WriteNormalizedFile}

// runTest is the cdx test pipeline for the scenario file at scenarioPath.
// It is called by runTestCmd, which "cdx test" dispatches to.
//
// ctx is the caller's context; runTest wraps it with
// signal.NotifyContext so SIGINT or SIGTERM cancels the build and stops
// the sandbox (lifecycle.Run's Stop) instead of killing cdx. There is
// no parent-death signal (Pdeathsig): if cdx itself is SIGKILLed, dpm
// and the sandbox are not killed, as lifecycle.Build and lifecycle.Run
// document. stderr gets one "cdx: test:" line per step that has
// something to say.
//
// The scenario path is made absolute with filepath.Abs and stays
// lexical: a path reached through a symlinked directory is not
// resolved, and filepath.EvalSymlinks is left open as the alternative.
//
// The steps, in order: check the --report path, if one was given
// (checkReportPath; exit 4 or 2, before anything runs); read the
// --golden file, if one was given (readGolden; exit 4 or 2, before
// anything runs); resolve and
// probe dpm (exit 2 on failure; the dpm line, then the warning, if
// any); find the project directory from the scenario's directory
// (printed even when refused; exit 2 when it cannot be checked, else
// 4); load the scenario relative to the
// project (exit 10 for a nil loader, else 4); refuse a scenario that
// build with a deadline
// (exit 4 when dpm itself exits non-zero, as the user's Daml failing to
// compile, unless the build context ended first; exit 2 for a start
// failure, a signal death or a cancel; confirmed by the maintainers on #151,
// question 6); Validate the
// whole document once (exit 4, including a typed selector that
// does not name an earlier step, the E3-X03 dangling reference; a
// DAR missing is named as possibly another package's), and refuse a
// step that names a user (exit 4);
// read the DARs (exit 4); boot the sandbox, build the per-party
// observer from it (p.observe, sandboxObserver in production; exit 2
// on error), and run with ledger.DefaultUserID as both the admin and
// the acting user (exit 2 on error). Every committed step is then
// read back per scenario party, so the report's steps[i].observed and
// steps[i].diff are filled; a read that cannot be proven complete is
// an inconclusive assertion (exit 6), not an error. After the report
// is written, a --golden run compares the normalized report with the
// golden byte for byte and prints the result (sayGoldenResult); a
// mismatch counts as one failed assertion. The exit code then comes
// from the assertion outcomes: any fail 1, else any inconclusive 6,
// else 0.
//
// A sandbox that does not stop cleanly after a run that produced its
// report (E4, issue #150) is exit 2 whatever the assertions said, by
// exitcode.Precedence (2 beats 1). The report is still written when
// --report was given, with the reason code in its run-level teardown
// field when one is agreed (artifact.TeardownLoopbackViolation), and the
// reason is printed on stderr.
//
// The scenario is validated only after the build, in the order the
// maintainers gave on #130 (comment 7388721128), so a DAR the build writes can
// exist when Validate looks for it.
func runTest(ctx context.Context, p testPipeline, scenarioPath string, stderr io.Writer) int {
	if p.reportPath != "" {
		if code, err := checkReportPath(p.reportPath, scenarioPath); err != nil {
			return testFail(stderr, code, err)
		}
	}
	if p.junitPath != "" {
		if code, err := checkJUnitPath(p.junitPath, scenarioPath, p.reportPath, p.goldenPath); err != nil {
			return testFail(stderr, code, err)
		}
	}
	if p.sarifPath != "" {
		if code, err := checkSarifPath(p.sarifPath, scenarioPath, p.reportPath, p.junitPath, p.goldenPath); err != nil {
			return testFail(stderr, code, err)
		}
	}
	// golden is the --golden file's content, read once before anything
	// runs; nil when no --golden was given.
	golden, code, err := readGolden(p.goldenPath, p.reportPath)
	if err != nil {
		return testFail(stderr, code, err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	dpm, err := resolveDPM(ctx, p.dpm)
	if err != nil {
		return testFail(stderr, 2, err)
	}
	testSay(stderr, dpm.note())
	if dpm.warning != "" {
		testSay(stderr, dpm.warning)
	}
	abs, err := filepath.Abs(scenarioPath)
	if err != nil {
		return testFail(stderr, 2, err)
	}
	proj, err := findProjectDir(filepath.Dir(abs))
	if proj != "" {
		testSay(stderr, projectNote(proj))
	}
	if errors.Is(err, errProjectCheck) {
		return testFail(stderr, 2, err)
	} else if errors.Is(err, errNoProject) {
		return testFail(stderr, 4, symlinkHint(filepath.Dir(abs), err))
	} else if err != nil {
		return testFail(stderr, 4, err)
	}
	// rel is the scenario path inside the project; findProjectDir
	// walked up from its directory, so it never starts with "..".
	rel, _ := filepath.Rel(proj, abs)
	// Capture the scenario bytes from the one confined, size-capped
	// read when SARIF or annotations need line numbers. A nil loader
	// is passed through unchanged so LoadFile still reports it.
	loader := p.loader
	var captured *capturingScenarioLoader
	if p.loader != nil && (p.sarifPath != "" || p.githubAnnotations) {
		captured = &capturingScenarioLoader{Loader: p.loader}
		loader = captured
	}
	doc, err := scenario.LoadFile(proj, rel, loader)
	if errors.Is(err, scenario.ErrNilLoader) {
		return testFail(stderr, 10, errNoLoader)
	} else if err != nil {
		return testFail(stderr, 4, scenarioErr(err))
	}
	cfg := lifecycle.Config{DPM: dpm.path, Dir: proj}
	if len(doc.Participants) > 0 {
		cfg.ParticipantCount = len(doc.Participants)
	}
	bctx, cancel := context.WithTimeout(ctx, p.buildTimeout)
	err = p.build(bctx, cfg)
	// cancelled is true when the build's deadline passed or ctx was
	// canceled; it is read before cancel() makes bctx.Err always set.
	cancelled := bctx.Err() != nil
	cancel()
	if err != nil {
		return testFail(stderr, buildExit(cancelled, err), buildErr(proj, dpm.path, p.buildTimeout, err))
	}
	if err := scenario.Validate(*doc, proj); err != nil {
		return testFail(stderr, 4, scenarioErr(err))
	} else if err := noStepUsers(*doc); err != nil {
		return testFail(stderr, 4, err)
	}
	dars, err := scenario.ReadDARs(*doc, proj)
	if err != nil {
		return testFail(stderr, 4, scenarioErr(err))
	}
	// rep is the run's report; it stays nil if the sandbox or run fails.
	// runErr is the error the run itself returned, kept apart from the
	// error boot returns, which may also hold a teardown failure.
	var rep *runner.Report
	var runErr error
	err = p.boot(ctx, cfg, func(ctx context.Context, env *lifecycle.Env) error {
		// deps are the runner's seams: the sandbox client uploads the
		// DARs, and submits run as the default user.
		deps := runner.Deps{Workspace: proj, Uploader: env.Ledger,
			AdminUserID: ledger.DefaultUserID, ActingUserID: ledger.DefaultUserID}
		if len(doc.Participants) > 0 {
			deps.Participants, runErr = buildMultiParticipantDeps(doc.Participants, env, p.observe != nil, p.prepare != nil)
			if runErr != nil {
				return runErr
			}
		} else {
			// With an observe seam (always, in production), every committed
			// step is also read back per party, which fills
			// steps[i].observed in the report (testobserve.go).
			if p.observe != nil {
				if deps.Observer, deps.End, runErr = p.observe(env); runErr != nil {
					return runErr
				}
			}
			// With a prepare seam (always, in production), every step's exact
			// submit request is prepared first, and the decoded prepared
			// transaction becomes the step's derived view (M3 S10).
			if p.prepare != nil {
				deps.Preparer = p.prepare(env)
			}
		}
		rep, runErr = p.run(ctx, env.Ledger, runnerScenario(*doc, dars), deps)
		return runErr
	})
	// td is set when the run finished and produced its report, and the
	// only thing wrong is that the sandbox did not stop cleanly.
	td := teardownOnly(err, runErr, rep)
	// A reader refused by the observer rights guard (C-12, design note
	// m2-test-runner-corpus.md D-5) is a policy outcome: exit 5 with the
	// reason code, no report, and no read was made with that reader.
	if errors.Is(runErr, observe.ErrObserverRights) {
		return testFail(stderr, int(exitcode.PolicyDenied), observerRightsErr(runErr))
	}
	if td == nil && (err != nil || rep == nil) {
		return testFail(stderr, 2, sandboxErr(err))
	}
	// codes are the exit codes that apply to this run; the highest in
	// exitcode.Precedence wins. A teardown failure is exit 2
	// (environment) and so beats a failed assertion (exit 1), the same
	// order the report-write comment below relies on. Its reason code is
	// recorded in the report and printed on stderr, so the assertion
	// outcomes and the teardown failure both reach the operator.
	var codes []exitcode.Code
	// cdx matrix: the run's evidence is printed as the visibility matrix
	// (matrixcmd.go); the assertions, report, JUnit and golden steps
	// below belong to cdx test only.
	if p.matrix != nil {
		if td != nil {
			testSay(stderr, teardownLine(td))
			codes = append(codes, exitcode.Environment)
		}
		return runMatrixMode(*doc, rep, p.matrix, codes, stderr)
	}
	// The assertions of the scenario (expect blocks and invariants) are
	// evaluated from what the run recorded and appended to the report
	// before it is written (testevaluate.go, issue #292 slice 2). A
	// scenario without assertions is left exactly as before.
	// Before that, steps[].derived is filled from each step's prepared
	// transaction, and a committed step whose prepared tree does not map
	// onto its committed events gets an inconclusive "<step>.derived"
	// assertion (exit 6, never pass; M3 S10, testevaluate.go deriveInto).
	deriveInto(*doc, rep)
	if err := evaluateInto(*doc, rep); err != nil {
		return testFail(stderr, int(exitcode.Resolve(append(codes, exitcode.Internal)...)), err)
	}
	if td != nil {
		rep.Document.Teardown = teardownCode(td)
		testSay(stderr, teardownLine(td))
		codes = append(codes, exitcode.Environment)
	}
	// The report is written before the exit code is chosen, so a run
	// whose assertions failed, or whose teardown failed, still leaves
	// its report behind. A write failure wins over the assertion result
	// (exit 2 beats 1), except a report over the size cap, which is
	// exit 4 like any other cap (exit 2 from a teardown failure still
	// beats that 4).
	// The scenario check runs again first: safeio does not know it.
	if p.reportPath != "" {
		if code, err := reportNotScenario(p.reportPath, scenarioPath); err != nil {
			return testFail(stderr, code, err)
		}
		write := p.writeReport
		if write == nil {
			write = artifact.WriteNormalizedFile
		}
		if err := write(p.reportPath, rep.Document); err != nil {
			code := exitcode.Environment
			if errors.Is(err, safeio.ErrTooLarge) {
				code = exitcode.InvalidInput
			}
			return testFail(stderr, int(exitcode.Resolve(append(codes, code)...)), reportErr(p.reportPath, err))
		}
	}
	// One line per step and a total, from the report only (testsummary.go);
	// they come before the golden result and change no exit code.
	saySummary(stderr, rep.Document)
	// The JUnit file is written after the report and, like it, before the
	// exit code is chosen. A write failure is exit 2 (4 over the size
	// cap) and beats the assertion result by exitcode.Precedence.
	if p.junitPath != "" {
		if code, err := writeJUnit(p.junitPath, rep.Suite, p.writeJUnit); err != nil {
			return testFail(stderr, int(exitcode.Resolve(append(codes, code)...)), err)
		}
	}
	// outcomes are the assertion outcomes, in report order.
	var outcomes []exitcode.Outcome
	for _, a := range rep.Document.Assertions {
		outcomes = append(outcomes, exitcode.Outcome(a.Outcome))
	}
	// The golden compare runs before SARIF and annotations are
	// written, so a mismatch or a failed compare is reported there
	// too. Its stderr lines are printed after the summary, as before.
	// goldenFindings are extra SARIF results and annotations for the
	// golden outcome; goldenErr is a failed compare, returned after
	// the SARIF file and annotations are written.
	var goldenFindings []sarif.Finding
	var goldenErr error
	goldenErrCode := exitcode.Environment
	goldenMismatch := false
	if golden != nil {
		// got is the run's report exactly as --report writes it,
		// including the run-level teardown code when teardown failed,
		// so a golden that expects a clean teardown fails the compare.
		got, err := normalizedBytes(rep.Document)
		if err != nil {
			if errors.Is(err, safeio.ErrTooLarge) {
				goldenErrCode = exitcode.InvalidInput
			}
			goldenErr = fmt.Errorf("could not normalize the report for the golden compare: %s", sanitize.String(err.Error()))
			goldenFindings = append(goldenFindings, sarif.Finding{ID: "golden", Outcome: "fail", Reason: "GOLDEN-COMPARE-FAILED"})
		} else if bytes.Equal(golden, got) {
			goldenMismatch = false
		} else {
			goldenMismatch = true
			// A mismatch is one more failed assertion: exit 1, which
			// outranks an inconclusive result but loses to a teardown
			// failure (exit 2) already in codes (exitcode.Precedence).
			outcomes = append(outcomes, exitcode.OutcomeFail)
			goldenFindings = append(goldenFindings, sarif.Finding{ID: "golden", Outcome: "fail", Reason: "GOLDEN-MISMATCH"})
		}
	}
	sarifURI := sarifScenarioURI(scenarioPath, rel)
	// located is the report with scenario line numbers filled in for
	// SARIF and annotations only; the JSON report and golden bytes are
	// unchanged. It uses the bytes captured at load time and does not
	// reread the file, so later edits cannot change the line numbers.
	located := rep.Document
	if captured != nil && captured.src != nil {
		located = sarif.LocateLines(rep.Document, captured.src)
	}
	if p.sarifPath != "" {
		if code, err := writeSarifFindings(p.sarifPath, located, sarifURI, goldenFindings, p.writeSarif); err != nil {
			return testFail(stderr, int(exitcode.Resolve(append(codes, code)...)), err)
		}
	}
	if p.githubAnnotations {
		_ = sarif.WriteGitHubAnnotationsWithFindings(stderr, located, sarifURI, goldenFindings)
	}
	if golden != nil {
		if goldenErr != nil {
			return testFail(stderr, int(exitcode.Resolve(append(codes, goldenErrCode)...)), goldenErr)
		}
		got := golden
		if goldenMismatch {
			got, _ = normalizedBytes(rep.Document)
		}
		sayGoldenResult(stderr, p.goldenPath, golden, got)
	}
	return int(exitcode.Resolve(append(codes, exitcode.FromOutcomes(outcomes))...))
}

// observerRightsErr is the exit 5 line of a refused reader. It starts
// with the fixed reason code so CI can match it, and carries only the
// observe component's fixed text (party id and breach kind), sanitized.
func observerRightsErr(err error) error {
	var re *observe.RightsError
	detail := "a reader holds rights other than exactly CanReadAs for its own party"
	if errors.As(err, &re) {
		detail = "the reader of " + re.Party + " " + re.Detail
	}
	return fmt.Errorf("%s: observer refused: %s; cdx observes only with users holding exactly CanReadAs for one party. No read was made with that user%s", observe.ReasonObserverRights, sanitize.String(detail), nextEndPeriod)
}

// msgTeardownFailed starts the stderr line for a sandbox that did not
// stop cleanly; nextTeardown ends it.
const (
	msgTeardownFailed = "the sandbox did not stop cleanly"
	nextTeardown      = "Check for leftover dpm or java processes from this run."
)

// teardownOnly returns the teardown failure in bootErr when that is
// the only thing that went wrong: the run returned no error and
// produced a report (rep), and the sandbox did not exit under the body
// (lifecycle.ErrSandboxExited). Otherwise it returns nil and the
// caller treats bootErr as a failed run (exit 2, no report).
// bootErr, runErr and rep are what the boot call and the run returned.
func teardownOnly(bootErr, runErr error, rep *runner.Report) *lifecycle.TeardownError {
	// td is the teardown failure inside bootErr, found with errors.As.
	var td *lifecycle.TeardownError
	if runErr != nil || rep == nil || !errors.As(bootErr, &td) || errors.Is(bootErr, lifecycle.ErrSandboxExited) {
		return nil
	}
	return td
}

// teardownCode maps a teardown failure to the reason code recorded in
// the report's run-level teardown field. Only a failure with an agreed
// code gets one (today artifact.TeardownLoopbackViolation); any other
// teardown failure returns "", so the field is left out rather than
// carrying free text. A new code needs agreement on issue #151 first.
func teardownCode(td *lifecycle.TeardownError) string {
	if errors.Is(td, lifecycle.ErrLoopbackViolation) {
		return artifact.TeardownLoopbackViolation
	}
	return ""
}

// teardownLine is the stderr line for a teardown failure. A failure
// with a reason code prints only that fixed code, never the sandbox's
// own text. Any other failure prints its cause without the package
// prefix, sanitized because it can quote process output.
func teardownLine(td *lifecycle.TeardownError) string {
	if code := teardownCode(td); code != "" {
		return fmt.Sprintf("%s: %s%s %s", msgTeardownFailed, code, nextEndPeriod, nextTeardown)
	}
	cause := strings.TrimPrefix(td.Err.Error(), "sandbox: ")
	return fmt.Sprintf("%s: %s%s %s", msgTeardownFailed, sanitize.String(cause), nextEndPeriod, nextTeardown)
}

// testSay writes one "cdx: test:" line to stderr, best effort.
func testSay(stderr io.Writer, line string) { _, _ = fmt.Fprintf(stderr, "cdx: test: %s\n", line) }

// testFail prints err as a "cdx: test:" line and returns code. For
// exit 4 the line is followed by the blank line and claims.Scope, like
// every other usage error (usageError).
func testFail(stderr io.Writer, code int, err error) int {
	if code == int(exitcode.InvalidInput) {
		return usageError(stderr, "cdx: test: "+err.Error())
	}
	testSay(stderr, err.Error())
	return code
}

// errNoLoader is the exit 10 line: the missing loader is cdx's own bug.
var errNoLoader = fmt.Errorf("internal error: this build has no scenario loader. %s", nextNoLoaderBug)

// buildExit maps a failed dpm build to an exit code. cancelled (the
// build context ended) is checked first and gives 2. Otherwise a
// non-zero exit of dpm itself, an *exec.ExitError with ExitCode() >= 0,
// is the user's Daml failing to compile: 4. A start failure or a death
// by signal (ExitCode() is -1) is 2. The maintainers confirmed this mapping on
// #151 (question 6); docs/cdx-test-exit-codes.md lists it with the
// rest of the cdx test exits.
func buildExit(cancelled bool, err error) int {
	var ee *exec.ExitError
	if !cancelled && errors.As(err, &ee) && ee.ExitCode() >= 0 {
		if strings.Contains(err.Error(), sdkNotInstalledMarker) {
			return int(exitcode.Environment)
		}
		return int(exitcode.InvalidInput)
	}
	return int(exitcode.Environment)
}

// buildErr picks the line for a failed build, with errors.Is and
// errors.As only. dpm ran when err holds an *exec.ExitError (or
// exec.ErrWaitDelay). If dpm did not run: a cancel is the
// canceled-before-start line, the deadline is the did-not-start line,
// and a start error is the could-not-start line. If dpm ran: the
// deadline is the stopped-at-the-time-limit line (with limit), a
// cancel is the canceled line, and anything else is the build-failed
// line with lifecycle's cause. The ones that name the directory end
// with dpm's own output lines as lifecycle kept them: the first line of
// err is "<ErrBuild>: <cause>" and the rest is the output tail.
func buildErr(proj, dpmPath string, limit time.Duration, err error) error {
	reason, startErr := startFailure(err)
	var ee *exec.ExitError
	ran := errors.As(err, &ee) || errors.Is(err, exec.ErrWaitDelay)
	deadline, canceled := errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled)
	cause, tail, _ := strings.Cut(strings.TrimPrefix(err.Error(), lifecycle.ErrBuild.Error()+": "), "\n")
	if tail != "" {
		tail = "\n" + tail
	}
	dir := safeio.DisplayPath(proj)
	switch {
	case !ran && canceled:
		return fmt.Errorf("%s%s", msgBuildCanceledEarly, nextEndPeriod)
	case !ran && deadline:
		return fmt.Errorf("%s%s", msgBuildStartTimeout, nextEndPeriod)
	case startErr && errors.Is(err, exec.ErrDot):
		return fmt.Errorf("dpm build could not start: %q: %s%s", safeio.DisplayPath(dpmPath), reason, nextEndPeriod)
	case startErr:
		return fmt.Errorf("dpm build could not start: %q: %s. %s", safeio.DisplayPath(dpmPath), reason, nextDPMExecutable)
	case deadline:
		return fmt.Errorf("dpm build stopped at the time limit (%s) in %q. Run \"dpm build\" in that directory to see whether it finishes.%s", limit, dir, tail)
	case canceled:
		return fmt.Errorf("dpm build was canceled in %q.%s", dir, tail)
	}
	if strings.Contains(err.Error(), sdkNotInstalledMarker) {
		return fmt.Errorf("%w: dpm build failed in %q with %s. %s%s", errDPMSDKMissing, dir, sdkNotInstalledMarker, nextInstallSDK, tail)
	}
	return fmt.Errorf("dpm build failed in %q: %s. Run \"dpm build\" in that directory to see the full output.%s", dir, cause, tail)
}

// reportErr is the line for a failed report write. The path and the
// cause both pass through safeio.DisplayPath and sanitize.String
// because the path is operator text and the cause may quote it.
func reportErr(path string, err error) error {
	return fmt.Errorf("could not write the report to %q: %s%s", safeio.DisplayPath(path), sanitize.String(err.Error()), nextEndPeriod)
}

// sandboxErr is the sandbox-failed line: a sandbox that exited early has its own
// words; any other error is shown without its package prefix.
func sandboxErr(err error) error {
	if errors.Is(err, lifecycle.ErrSandboxExited) {
		return fmt.Errorf("%s%s", msgSandboxStopped, nextEndPeriod)
	}
	reason := "it ended without producing a report"
	if err != nil {
		reason = strings.TrimPrefix(strings.TrimPrefix(err.Error(), "lifecycle: "), "runner: ")
	}
	return fmt.Errorf("the sandbox run failed: %s%s", reason, nextEndPeriod)
}

// scenarioErr rewrites the two scenario errors a user can fix by name,
// found with errors.Is and errors.As on the scenario sentinels, and
// passes every other scenario error through unchanged.
func scenarioErr(err error) error {
	// se carries the DAR path, already through safeio.DisplayPath.
	var se *scenario.Error
	switch {
	case errors.Is(err, scenario.ErrNoSteps):
		return fmt.Errorf("the scenario has no steps. %s", nextAddStep)
	case errors.Is(err, scenario.ErrMissingDAR) && errors.As(err, &se):
		return fmt.Errorf("DAR %q is missing after dpm build. %s", se.Detail, nextCheckDAR)
	}
	return err
}

// symlinkHint replaces the "no daml.yaml found" error with the symlink
// text when dir, the scenario's directory, is not its own real path
// (filepath.EvalSymlinks differs). It does not check that the link
// caused the miss, so it fires for any symlinked ancestor of dir, for
// example /tmp or /var on macOS. It names the outer link: the one
// nearest the filesystem root on the lexical path, found with Lstat. If
// the real path cannot be had, or no link is found, err is returned
// unchanged. The exit code stays 4.
func symlinkHint(dir string, err error) error {
	if real, e := filepath.EvalSymlinks(dir); e != nil || real == dir {
		return err
	}
	// link is the outermost symbolic link seen so far.
	link := ""
	for p := dir; ; p = filepath.Dir(p) {
		if fi, e := os.Lstat(p); e == nil && fi.Mode()&os.ModeSymlink != 0 {
			link = p
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if link == "" {
		return err
	}
	return fmt.Errorf("no daml.yaml found in %q or any directory above it. %q is a symbolic link, and cdx looks above the link, not above its target. %s", safeio.DisplayPath(dir), safeio.DisplayPath(link), nextRealPath)
}

// noStepUsers refuses a step that names a user: scenario.Validate
// (scenario.go, checkUserRefs) accepts a declared one, but
// Document.ToRunner drops it, so the step would silently run as the
// default user. The first such step in file order is reported.
func noStepUsers(doc scenario.Document) error {
	for _, st := range doc.Steps {
		if st.User != "" {
			return fmt.Errorf("step %q names user %q, which cdx test does not support yet. %s", safeio.DisplayPath(st.ID), safeio.DisplayPath(st.User), nextRemoveStepUser)
		}
	}
	return nil
}

// startFailure reports whether err says dpm never started: the exec
// error is a *fs.PathError or *exec.Error (found with errors.As, never
// by text), not an *exec.ExitError. reason is the system error text
// without Go's "fork/exec <path>" prefix (for example "permission
// denied"), except exec.ErrNotFound, which reads "not found" (Go's
// text names $PATH, but the path shown is absolute), and exec.ErrDot,
// which names a relative PATH entry instead of Go's current-directory
// wording.
func startFailure(err error) (reason string, ok bool) {
	// pe and xe are the two kinds of start error os/exec returns.
	var pe *fs.PathError
	var xe *exec.Error
	switch {
	case errors.As(err, &pe):
		return pe.Err.Error(), true
	case errors.Is(err, exec.ErrNotFound):
		return "not found", true
	case errors.Is(err, exec.ErrDot):
		return `found only through a relative PATH entry (such as "."); use an absolute path in PATH or set CDX_DPM`, true
	case errors.As(err, &xe):
		return xe.Err.Error(), true
	}
	return "", false
}
