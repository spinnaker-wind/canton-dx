// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

// dryruncmd.go: "cdx dry-run" (issue #74, M3 plan slice S8). It prepares
// ONE Daml command on a throw-away LOCAL sandbox (loopback only, auth
// off, J4S flag forced by internal/backend/sandbox) and prints the
// interpreted tree, the required authorizers and the cost estimation.
// It never executes or submits the prepared transaction. The engine is
// internal/dryrun; this file parses the command line, checks every
// input BEFORE dpm or the sandbox starts (exit 4 well under a second),
// builds the project, boots the sandbox through internal/lifecycle
// (which stops it on return, error, panic and SIGINT/SIGTERM) and maps
// the result to the SPEC section 7 exit table:
//
//	0  answered: interpretable, or rejected without --expect-success
//	3  rejected and --expect-success was given
//	2  environment: dpm, build, sandbox, ledger reads, undecodable
//	   answer, ledger end moved, teardown failure
//	4  invalid input (always before boot), including any --endpoint
//	10 internal error (a bug in cdx)
//
// Exit 5 (policy) is NOT produced in M3: sandbox auth is off and remote
// endpoints are refused, so no policy rule applies (M3 plan L-1, L-6).

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spinnaker-wind/canton-dx/internal/claims"
	"github.com/spinnaker-wind/canton-dx/internal/dryrun"
	"github.com/spinnaker-wind/canton-dx/internal/exitcode"
	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/parties"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
	"github.com/spinnaker-wind/canton-dx/internal/safeio"
	"github.com/spinnaker-wind/canton-dx/internal/sanitize"
	"github.com/spinnaker-wind/canton-dx/internal/scenario"
)

// dryRunHelp is the help text of "cdx dry-run" without the closing scope
// sentence (runDryRunWith appends claims.Scope). The help test pins it.
const dryRunHelp = `usage: cdx dry-run SCENARIO --step ID [--expect-success] [--format text|json]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --create TEMPLATE [--args JSON|@FILE] [flags]
       cdx dry-run --dar PATH --act-as PARTY [--party PARTY] --exercise CONTRACT_ID --choice CHOICE [--template TEMPLATE] [--args JSON|@FILE] [flags]

Prepare one Daml command on a throw-away local sandbox and show what the
ledger would do, without committing it: the interpreted transaction tree,
the parties whose authority the root action needs, and the participant's
cost estimation. Nothing is executed or submitted. The ledger end is read
before and after the prepare call and must not change.

Scenario form: the steps before --step ID run for real on the throw-away
sandbox (so the step can use their contracts); step ID is prepared, not
submitted, and no later step runs.

Ad-hoc form: the parties named by --act-as and --party are allocated, the
DAR is uploaded, and one create or exercise is prepared. In --args, a
string "$Name" is replaced by the ledger id of party Name.

Examples:
  cdx dry-run scenarios/note.scenario.yaml --step create
  cdx dry-run --dar .daml/dist/app-0.0.1.dar --act-as Alice --party Bob --create '#app:Main:Note' --args '{"owner":"$Alice","reader":"$Bob","label":"hi"}'

Flags:
  --step string         scenario step to prepare (scenario form)
  --dar string          DAR to upload, relative to the project (ad-hoc form)
  --project string      Daml project directory (ad-hoc form; default: the nearest directory with daml.yaml at or above the current one)
  --act-as string       acting party name; repeat or comma-separate for several (ad-hoc form)
  --party string        extra party to allocate, for example an observer; repeatable (ad-hoc form)
  --create string       template to create: #package-name:Module:Template or <package-id>:Module:Template
  --exercise string     contract id to exercise (lowercase hex)
  --choice string       choice to exercise (with --exercise)
  --template string     template of the exercised contract (optional, with --exercise)
  --args string         arguments as a JSON object, or @FILE to read them from FILE under the current directory
  --expect-success      exit 3 when the participant rejects the command
  --format string       output format: text or json (default "text")
  -h, --help            show this help

Exit codes: 0 answered (interpretable, or rejected without --expect-success),
3 rejected with --expect-success, 2 environment, 4 invalid input, 10 internal.
Exit 5 is not used in this version. --endpoint is refused (exit 4): this
version talks only to its own local sandbox; remote endpoints are planned
for a future release.
`

// dryRunHint closes a dry-run usage error.
const dryRunHint = "Run \"cdx dry-run --help\" for options."

// listFlag is a repeatable string flag; each use may also hold a
// comma-separated list. Empty items are kept so they can be refused.
type listFlag []string

// String returns the joined value (flag.Value).
func (l *listFlag) String() string { return strings.Join(*l, ",") }

// Set appends one use's items (flag.Value).
func (l *listFlag) Set(v string) error {
	*l = append(*l, strings.Split(v, ",")...)
	return nil
}

// dryRunOpts is the parsed, validated command line.
type dryRunOpts struct {
	// scenarioPath and step select the scenario form.
	scenarioPath, step string
	// dar and project locate the ad-hoc DAR and project.
	dar, project string
	// actAs are the acting party names; extra the other parties to allocate.
	actAs, extra []string
	// cmd is the validated command; its arguments still hold $Name tokens.
	cmd dryrun.Command
	// args is the parsed --args object (with $Name tokens).
	args map[string]any
	// expectSuccess turns a rejection into exit 3.
	expectSuccess bool
	// format is "text" or "json".
	format string
}

// dryRunPipeline holds the seams; production is osDryRunPipeline.
type dryRunPipeline struct {
	// loader parses scenario files: scenario.YAMLLoader, the hardened
	// loader of issue #74's intake conditions (I-6: no second YAML path).
	loader scenario.Loader
	// dpm finds and probes dpm.
	dpm dpmEnv
	// build runs dpm build (lifecycle.Build).
	build func(context.Context, lifecycle.Config) error
	// boot runs the body against a fresh sandbox (lifecycle.Run).
	boot func(context.Context, lifecycle.Config, func(context.Context, *lifecycle.Env) error) error
	// buildTimeout bounds dpm build.
	buildTimeout time.Duration
	// readArgs is the confined read for --args @FILE (safeio.ReadFile).
	readArgs dryrun.ReadFileFunc
	// getwd returns the current directory: the --args @FILE root and
	// the default ad-hoc project search start.
	getwd func() (string, error)
}

// osDryRunPipeline is the production pipeline.
var osDryRunPipeline = dryRunPipeline{loader: scenario.YAMLLoader{}, dpm: osDPMEnv, build: lifecycle.Build, boot: lifecycle.Run,
	buildTimeout: defaultBuildTimeout, readArgs: safeio.ReadFile, getwd: os.Getwd}

// runDryRunCmd implements "cdx dry-run". args is the argument list after
// "dry-run". It returns the process exit code.
func runDryRunCmd(args []string, stdout, stderr io.Writer) int {
	return runDryRunWith(context.Background(), osDryRunPipeline, args, stdout, stderr)
}

// runDryRunWith is runDryRunCmd with the pipeline injected.
func runDryRunWith(ctx context.Context, p dryRunPipeline, args []string, stdout, stderr io.Writer) int {
	opts, code, err := parseDryRun(p, args)
	if errors.Is(err, flag.ErrHelp) {
		return emit(stdout, stderr, dryRunHelp+"\n"+claims.Scope+"\n")
	}
	if err != nil {
		return dryFail(stderr, code, err)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	return dryRun(ctx, p, opts, stdout, stderr)
}

// parseDryRun parses and validates the whole command line. Nothing is
// started. The code is 4 for every user error (2 when an --args file
// exists but cannot be read, or the current directory is unreadable).
func parseDryRun(p dryRunPipeline, args []string) (dryRunOpts, int, error) {
	fs := flag.NewFlagSet("dry-run", flag.ContinueOnError)
	step := fs.String("step", "", "")
	dar := fs.String("dar", "", "")
	project := fs.String("project", "", "")
	var actAs, extra listFlag
	fs.Var(&actAs, "act-as", "")
	fs.Var(&extra, "party", "")
	create := fs.String("create", "", "")
	exercise := fs.String("exercise", "", "")
	choice := fs.String("choice", "", "")
	template := fs.String("template", "", "")
	argsText := fs.String("args", "", "")
	expect := fs.Bool("expect-success", false, "")
	format := fs.String("format", "text", "")
	// --endpoint exists only to be refused with a clear message: remote
	// endpoints are out of scope for M3 (#72), and the refusal comes
	// before anything else is checked or started.
	fs.String("endpoint", "", "")
	operands, err := parseFlags(fs, args)
	// set records which flags were given at all.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	var oe *optionError
	switch {
	case errors.Is(err, flag.ErrHelp):
		return dryRunOpts{}, 0, err
	case errors.As(err, &oe) && oe.Token == "--endpoint":
		return dryRunOpts{}, 4, errEndpoint()
	case errors.As(err, &oe) && oe.MissingValue:
		return dryRunOpts{}, 4, fmt.Errorf("option %q needs a value.\n%s", safeio.DisplayPath(oe.Token), dryRunHint)
	case errors.As(err, &oe):
		return dryRunOpts{}, 4, fmt.Errorf("unknown option %q.\n%s", safeio.DisplayPath(oe.Token), dryRunHint)
	case err != nil:
		return dryRunOpts{}, 4, fmt.Errorf("%s", safeio.DisplayPath(err.Error()))
	case set["endpoint"]:
		return dryRunOpts{}, 4, errEndpoint()
	case *format != "text" && *format != "json":
		return dryRunOpts{}, 4, fmt.Errorf("--format must be text or json, not %q.\n%s", safeio.DisplayPath(*format), dryRunHint)
	}
	o := dryRunOpts{expectSuccess: *expect, format: *format}
	adhoc := false
	for _, k := range []string{"dar", "project", "act-as", "party", "create", "exercise", "choice", "template", "args"} {
		adhoc = adhoc || set[k]
	}
	if len(operands) > 0 || set["step"] {
		switch {
		case adhoc:
			return o, 4, fmt.Errorf("a scenario file and the ad-hoc options (--dar, --project, --act-as, --party, --create, --exercise, --choice, --template, --args) cannot be combined.\n%s", dryRunHint)
		case len(operands) == 0:
			return o, 4, fmt.Errorf("--step needs a scenario file.\n%s", dryRunHint)
		case len(operands) > 1:
			return o, 4, fmt.Errorf("unexpected argument %q; give one scenario file.\n%s", safeio.DisplayPath(operands[1]), dryRunHint)
		case *step == "":
			return o, 4, fmt.Errorf("a scenario dry-run needs --step ID.\n%s", dryRunHint)
		}
		o.scenarioPath, o.step = operands[0], *step
		return o, 0, nil
	}
	if !adhoc {
		return o, 4, fmt.Errorf("give a scenario file with --step, or an ad-hoc command (--create or --exercise).\n%s", dryRunHint)
	}
	switch {
	case (*create == "") == (*exercise == ""):
		return o, 4, fmt.Errorf("give exactly one of --create or --exercise.\n%s", dryRunHint)
	case *create != "" && (set["choice"] || set["template"]):
		return o, 4, fmt.Errorf("--choice and --template go with --exercise, not --create.\n%s", dryRunHint)
	case *exercise != "" && *choice == "":
		return o, 4, fmt.Errorf("--exercise needs --choice.\n%s", dryRunHint)
	case *dar == "":
		return o, 4, fmt.Errorf("the ad-hoc form needs --dar PATH (the DAR to upload, relative to the project).\n%s", dryRunHint)
	case len(actAs) == 0:
		return o, 4, fmt.Errorf("the ad-hoc form needs --act-as PARTY.\n%s", dryRunHint)
	}
	// seen holds every declared party name, to refuse duplicates and to
	// check the $Name tokens in --args.
	seen := map[string]bool{}
	for _, group := range [][]string{actAs, extra} {
		for _, name := range group {
			if !dryrun.ValidPartyName(name) {
				return o, 4, fmt.Errorf("party name %q is not valid (a letter, then letters, digits, _ or -; at most %d bytes).\n%s", safeio.DisplayPath(name), dryrun.MaxPartyNameBytes, dryRunHint)
			}
			if seen[name] {
				return o, 4, fmt.Errorf("party %q is named twice.\n%s", safeio.DisplayPath(name), dryRunHint)
			}
			seen[name] = true
		}
	}
	wd, err := p.getwd()
	if err != nil {
		return o, 2, fmt.Errorf("could not read the current directory: %s", sanitize.String(err.Error()))
	}
	argv, err := dryrun.LoadArgs(*argsText, wd, p.readArgs)
	if err != nil {
		if errors.Is(err, dryrun.ErrInput) {
			return o, 4, fmt.Errorf("%s\n%s", inputText(err), dryRunHint)
		}
		return o, 2, err
	}
	names, err := dryrun.PartyTokens(argv)
	if err != nil {
		return o, 4, fmt.Errorf("%s\n%s", inputText(err), dryRunHint)
	}
	for _, n := range names {
		if !seen[n] {
			return o, 4, fmt.Errorf("--args names party %q, which is not declared with --act-as or --party.\n%s", safeio.DisplayPath(n), dryRunHint)
		}
	}
	// The command is validated now, with the $Name tokens still in place;
	// it is rebuilt after allocation with the real party ids.
	if *create != "" {
		o.cmd, err = dryrun.NewCreate(*create, argv)
	} else {
		o.cmd, err = dryrun.NewExercise(*template, *exercise, *choice, argv)
	}
	if err != nil {
		return o, 4, fmt.Errorf("%s\n%s", inputText(err), dryRunHint)
	}
	o.dar, o.project, o.actAs, o.extra, o.args = *dar, *project, actAs, extra, argv
	return o, 0, nil
}

// errEndpoint returns the exit 4 message for any --endpoint use.
func errEndpoint() error {
	return fmt.Errorf("--endpoint is not supported: this version prepares only on its own local sandbox; remote endpoints are planned for a future release. Nothing was started.\n%s", dryRunHint)
}

// inputText strips the ErrInput prefix from a dryrun input error.
func inputText(err error) string {
	return strings.TrimPrefix(err.Error(), dryrun.ErrInput.Error()+": ")
}

// dryRun runs a validated dry-run: dpm, project, scenario or DAR, build,
// boot, prepare, report, exit code.
func dryRun(ctx context.Context, p dryRunPipeline, o dryRunOpts, stdout, stderr io.Writer) int {
	dpm, err := resolveDPM(ctx, p.dpm)
	if err != nil {
		return dryFail(stderr, 2, err)
	}
	drySay(stderr, dpm.note())
	if dpm.warning != "" {
		drySay(stderr, dpm.warning)
	}
	// start is where the project search begins.
	var start string
	switch {
	case o.scenarioPath != "":
		abs, err := filepath.Abs(o.scenarioPath)
		if err != nil {
			return dryFail(stderr, 2, err)
		}
		start = filepath.Dir(abs)
	case o.project != "":
		start = o.project
	default:
		if start, err = p.getwd(); err != nil {
			return dryFail(stderr, 2, err)
		}
	}
	proj, err := findProjectDir(start)
	if proj != "" {
		drySay(stderr, projectNote(proj))
	}
	switch {
	case errors.Is(err, errProjectCheck):
		return dryFail(stderr, 2, err)
	case err != nil:
		return dryFail(stderr, 4, err)
	}
	var doc *scenario.Document
	targetIndex := -1
	if o.scenarioPath != "" {
		abs, _ := filepath.Abs(o.scenarioPath)
		rel, _ := filepath.Rel(proj, abs)
		doc, err = scenario.LoadFile(proj, rel, p.loader)
		if errors.Is(err, scenario.ErrNilLoader) {
			return dryFail(stderr, 10, errNoLoader)
		} else if err != nil {
			return dryFail(stderr, 4, scenarioErr(err))
		}
		for i, st := range doc.Steps {
			if st.ID == o.step {
				targetIndex = i
			}
		}
		if targetIndex < 0 {
			return dryFail(stderr, 4, fmt.Errorf("the scenario has no step %q.\n%s", safeio.DisplayPath(o.step), dryRunHint))
		}
	}
	cfg := lifecycle.Config{DPM: dpm.path, Dir: proj}
	bctx, cancel := context.WithTimeout(ctx, p.buildTimeout)
	err = p.build(bctx, cfg)
	cancelled := bctx.Err() != nil
	cancel()
	if err != nil {
		return dryFail(stderr, buildExit(cancelled, err), buildErr(proj, dpm.path, p.buildTimeout, err))
	}
	// dars are the archive bytes, read through the hardened DAR reader.
	var dars []scenario.DAR
	if doc != nil {
		if err := scenario.Validate(*doc, proj); err != nil {
			return dryFail(stderr, 4, scenarioErr(err))
		} else if err := noStepUsers(*doc); err != nil {
			return dryFail(stderr, 4, err)
		}
		dars, err = scenario.ReadDARs(*doc, proj)
	} else {
		dars, err = scenario.ReadDARs(scenario.Document{DARs: []string{o.dar}}, proj)
	}
	if err != nil {
		return dryFail(stderr, 4, scenarioErr(err))
	}
	// rep is the answer; bodyCode the exit code the body chose on error.
	var rep dryrun.Report
	var bodyCode int
	err = p.boot(ctx, cfg, func(ctx context.Context, env *lifecycle.Env) error {
		var berr error
		if doc != nil {
			rep, bodyCode, berr = dryRunScenario(ctx, *doc, dars, targetIndex, env.Ledger)
		} else {
			rep, bodyCode, berr = dryRunAdhoc(ctx, o, dars, env.Ledger)
		}
		return berr
	})
	var td *lifecycle.TeardownError
	answered := rep.Schema != ""
	if err != nil && answered && errors.As(err, &td) && !errors.Is(err, lifecycle.ErrSandboxExited) {
		// The dry-run answered but the sandbox did not stop cleanly: the
		// answer is printed, then exit 2 (teardown beats any answer).
		_ = writeDryReport(stdout, o.format, rep)
		drySay(stderr, teardownLine(td))
		return int(exitcode.Environment)
	}
	if err != nil {
		if errors.Is(err, lifecycle.ErrSandboxExited) {
			return dryFail(stderr, 2, fmt.Errorf("%s%s", msgSandboxStopped, nextEndPeriod))
		}
		code := bodyCode
		if code == 0 {
			code = 2
		}
		return dryFail(stderr, code, bodyErr(err))
	}
	if werr := writeDryReport(stdout, o.format, rep); werr != nil {
		return dryFail(stderr, 2, fmt.Errorf("could not write the result: %s", sanitize.String(werr.Error())))
	}
	if rep.Outcome == dryrun.OutcomeRejected && o.expectSuccess {
		drySay(stderr, "the participant rejected the command and --expect-success was given")
		return int(exitcode.LedgerRejected)
	}
	return int(exitcode.OK)
}

// bodyErr strips internal package prefixes from a body error; text from
// the ledger is already sanitized, and the whole line is sanitized again.
func bodyErr(err error) error {
	s := err.Error()
	for _, pre := range []string{"lifecycle: ", dryrun.ErrEnvironment.Error() + ": ", dryrun.ErrInput.Error() + ": "} {
		s = strings.ReplaceAll(s, pre, "")
	}
	return errors.New(sanitize.String(s))
}

// writeDryReport prints the report as text or JSON.
func writeDryReport(w io.Writer, format string, r dryrun.Report) error {
	if format == "json" {
		return dryrun.WriteJSON(w, r)
	}
	return dryrun.WriteText(w, r)
}

// bodyFail maps a dryrun error to its exit code: input 4, else 2.
func bodyFail(err error) int {
	if errors.Is(err, dryrun.ErrInput) {
		return 4
	}
	return 2
}

// sandboxLedger is what the boot body needs from the sandbox client:
// *ledger.Client satisfies it. Tests pass the real client pointed at an
// httptest server.
type sandboxLedger interface {
	dryrun.Ledger
	runner.Ledger
	runner.DARUploader
}

// dryRunScenario runs the steps before the target for real through the
// unchanged scenario runner over a dryrun.Interceptor, then prepares the
// captured target step. It returns the report, or an exit code and error.
func dryRunScenario(ctx context.Context, doc scenario.Document, dars []scenario.DAR, target int, led sandboxLedger) (dryrun.Report, int, error) {
	sc := doc.ToRunnerWithDARs(dars)
	// Steps after the target are dropped: they can never run.
	sc.Steps = sc.Steps[:target+1]
	ic := dryrun.NewInterceptor(led, sc.Steps[target].ID, target)
	rep, err := runner.RunWith(ctx, ic, sc, runner.Deps{Uploader: led,
		AdminUserID: ledger.DefaultUserID, ActingUserID: ledger.DefaultUserID})
	if err != nil {
		return dryrun.Report{}, 2, fmt.Errorf("scenario setup failed: %w", err)
	}
	// Every step before the target must have passed its own expectation
	// (committed, or rejected when marked fails); otherwise the target's
	// context does not exist: exit 4 for a failed step, 2 for a step the
	// ledger never decided.
	for i := 0; i < target && i < len(rep.Document.Assertions); i++ {
		a := rep.Document.Assertions[i]
		switch a.Outcome {
		case "pass":
		case "inconclusive":
			return dryrun.Report{}, 2, fmt.Errorf("setup step %q did not finish: %s", safeio.DisplayPath(sc.Steps[i].ID), sanitize.String(a.Reason))
		default:
			return dryrun.Report{}, 4, fmt.Errorf("setup step %q failed: %s", safeio.DisplayPath(sc.Steps[i].ID), sanitize.String(a.Reason))
		}
	}
	req, ok := ic.Captured()
	if !ok || len(req.Commands) != 1 {
		return dryrun.Report{}, 4, fmt.Errorf("step %q could not be built (a selector or party in it did not resolve); run \"cdx test\" on the scenario for details", safeio.DisplayPath(sc.Steps[target].ID))
	}
	cmd, err := dryrun.Reencode(req.Commands[0])
	if err != nil {
		return dryrun.Report{}, 4, err
	}
	names := dryrun.Names{}
	for name, id := range rep.Document.Parties {
		names[id] = name
	}
	return prepareAndReport(ctx, led, req.CommandID+"-dry-run", req.ActAs, cmd, req.Disclosed,
		dryrun.Input{Mode: "scenario", Step: sc.Steps[target].ID, ActAs: req.ActAs, Names: names})
}

// dryRunAdhoc uploads the DAR, allocates the named parties, substitutes
// $Name tokens, rebuilds the command with the real ids and prepares it.
func dryRunAdhoc(ctx context.Context, o dryRunOpts, dars []scenario.DAR, led sandboxLedger) (dryrun.Report, int, error) {
	for _, d := range dars {
		if err := led.UploadDAR(ctx, d.Data); err != nil {
			return dryrun.Report{}, 2, fmt.Errorf("could not upload DAR %q: %s", safeio.DisplayPath(d.Path), sanitize.String(err.Error()))
		}
	}
	run, err := parties.NewRun()
	if err != nil {
		return dryrun.Report{}, 10, err
	}
	pmap := parties.NewMap()
	// ids maps symbolic name to ledger id; names the reverse for output.
	ids := map[string]string{}
	names := dryrun.Names{}
	for _, group := range [][]string{o.actAs, o.extra} {
		for _, name := range group {
			id, err := parties.Allocate(ctx, led, run, pmap, name)
			if err != nil {
				return dryrun.Report{}, 2, fmt.Errorf("could not allocate party %q: %s", safeio.DisplayPath(name), sanitize.String(err.Error()))
			}
			ids[name], names[id] = id, name
		}
	}
	var actAs []string
	for _, name := range o.actAs {
		actAs = append(actAs, ids[name])
	}
	sub, err := dryrun.SubstituteParties(o.args, ids)
	if err != nil {
		return dryrun.Report{}, 4, err
	}
	args, _ := sub.(map[string]any)
	var cmd dryrun.Command
	if o.cmd.Kind == dryrun.KindCreate {
		cmd, err = dryrun.NewCreate(o.cmd.TemplateID, args)
	} else {
		cmd, err = dryrun.NewExercise(o.cmd.TemplateID, o.cmd.ContractID, o.cmd.Choice, args)
	}
	if err != nil {
		return dryrun.Report{}, 4, err
	}
	return prepareAndReport(ctx, led, "cdx-dry-run-"+run.ID(), actAs, cmd, nil,
		dryrun.Input{Mode: string(cmd.Kind), ActAs: actAs, Names: names})
}

// prepareAndReport builds the request, prepares once inside the
// ledger-end bracket, and builds the report.
func prepareAndReport(ctx context.Context, dl dryrun.Ledger, commandID string, actAs []string, cmd dryrun.Command,
	disclosed []ledger.DisclosedContract, in dryrun.Input) (dryrun.Report, int, error) {
	if len(commandID) > 255 {
		commandID = commandID[:255]
	}
	req, err := dryrun.BuildRequest(ctx, dl, commandID, actAs, cmd, disclosed)
	if err != nil {
		return dryrun.Report{}, bodyFail(err), err
	}
	ans, err := prepareSettled(ctx, dl, req)
	if err != nil {
		return dryrun.Report{}, bodyFail(err), err
	}
	return dryrun.NewReport(in, ans), 0, nil
}

// drySay writes one "cdx: dry-run:" line to stderr, best effort.
func drySay(stderr io.Writer, line string) { _, _ = fmt.Fprintf(stderr, "cdx: dry-run: %s\n", line) }

// dryFail prints err and returns code; exit 4 adds the scope sentence,
// like every other usage error (usageError).
func dryFail(stderr io.Writer, code int, err error) int {
	if code == int(exitcode.InvalidInput) {
		return usageError(stderr, "cdx: dry-run: "+err.Error())
	}
	drySay(stderr, err.Error())
	return code
}
