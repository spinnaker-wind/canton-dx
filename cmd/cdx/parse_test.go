// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"errors"
	"flag"
	"reflect"
	"testing"
)

// newTestFlags builds the toy flag set the parser tests share: a string
// flag --report and a bool flag --quiet. It stands in for a command
// that, unlike "version", accepts an operand.
//
// out is the buffer the flag set is wired to before parseFlags runs; the
// tests read it afterwards to prove the parser itself wrote nothing. The
// first result is the flag set. The second result is the address of the
// --report value, so a test can read what was parsed.
func newTestFlags(out *bytes.Buffer) (*flag.FlagSet, *string) {
	// fs is the flag set under test. ContinueOnError makes Parse return
	// errors instead of exiting the process.
	fs := flag.NewFlagSet("toy", flag.ContinueOnError)
	fs.SetOutput(out)
	// report is where --report stores its value; empty means not given.
	report := fs.String("report", "", "report path")
	fs.Bool("quiet", false, "less output")
	return fs, report
}

// TestParseFlagsAnyPosition checks the grammar the shared parser gives every command that uses it:
// flags may come before, between, or after operands, "--" ends flag
// parsing, and the operands come back in the order typed.
//
// Why it matters: "cdx test file.yaml --report out.json" must work as
// well as "cdx test --report out.json file.yaml". One shared parser keeps that
// true for each command that adopts it.
//
// t is the test handle.
func TestParseFlagsAnyPosition(t *testing.T) {
	// rows are the cases; each name reads as a sentence.
	rows := []struct {
		// name says what the case shows.
		name string
		// args is the argument list given to parseFlags.
		args []string
		// wantOperands is the operand list expected back (nil for none).
		wantOperands []string
		// wantReport is the --report value expected after parsing.
		wantReport string
	}{
		{"no arguments", nil, nil, ""},
		{"flag before the operand", []string{"--report", "r.json", "a.yaml"}, []string{"a.yaml"}, "r.json"},
		{"flag after the operand", []string{"a.yaml", "--report", "r.json"}, []string{"a.yaml"}, "r.json"},
		{"flags on both sides", []string{"--quiet", "a.yaml", "--report=r.json"}, []string{"a.yaml"}, "r.json"},
		{"several operands keep their order", []string{"a", "--quiet", "b", "c"}, []string{"a", "b", "c"}, ""},
		{"-- ends flags", []string{"a", "--", "--report", "r.json"}, []string{"a", "--report", "r.json"}, ""},
		{"a flag before -- still counts", []string{"--report", "r.json", "--", "a"}, []string{"a"}, "r.json"},
		{"a lone dash is an operand", []string{"-", "--quiet"}, []string{"-"}, ""},
		{"help after -- is an ordinary operand", []string{"--", "--help"}, []string{"--help"}, ""},
	}
	for _, r := range rows {
		// out must stay empty: the parser never writes.
		var out bytes.Buffer
		fs, report := newTestFlags(&out)
		got, err := parseFlags(fs, r.args)
		if err != nil {
			t.Errorf("%s: unexpected error %v", r.name, err)
			continue
		}
		if !reflect.DeepEqual(got, r.wantOperands) || *report != r.wantReport {
			t.Errorf("%s: operands = %q, report = %q; want %q and %q", r.name, got, *report, r.wantOperands, r.wantReport)
		}
		if out.Len() != 0 {
			t.Errorf("%s: parser wrote %q", r.name, out.String())
		}
	}
}

// TestParseFlagsErrors checks the three error shapes the caller turns
// into words: a help request, an unknown option, and an option that
// needs a value. It also checks that help is only a help request before
// "--", that a "--" is never taken as an option's value, and that the
// parser never writes to the flag set's output.
//
// Why it matters: callers print their own "cdx:" messages, so the
// parser must report what went wrong in a form they can rely on and
// must not print Go's own text.
//
// t is the test handle.
func TestParseFlagsErrors(t *testing.T) {
	// rows are the cases; each name reads as a sentence.
	rows := []struct {
		// name says what the case shows.
		name string
		// args is the argument list given to parseFlags.
		args []string
		// wantHelp is true when the error must be flag.ErrHelp.
		wantHelp bool
		// want is the *optionError the parser must return; ignored when
		// wantHelp is true.
		want optionError
	}{
		{"-h asks for help", []string{"-h"}, true, optionError{"", false}},
		{"--help after an operand asks for help", []string{"a", "--help"}, true, optionError{"", false}},
		{"help before -- wins over operands after it", []string{"--help", "--", "a"}, true, optionError{"", false}},
		{"an unknown option is named with two dashes", []string{"--nope"}, false, optionError{"--nope", false}},
		{"an unknown option written with one dash is shown with two", []string{"-nope"}, false, optionError{"--nope", false}},
		{"an unknown option after an operand is found", []string{"a", "--nope"}, false, optionError{"--nope", false}},
		{"an option that needs a value says so", []string{"--report"}, false, optionError{"--report", true}},
		{"-- is not taken as the option's value", []string{"--report", "--", "a"}, false, optionError{"--report", true}},
		{"bad flag syntax is reported with the typed token", []string{"---x"}, false, optionError{"---x", false}},
	}
	for _, r := range rows {
		var out bytes.Buffer
		fs, _ := newTestFlags(&out)
		_, err := parseFlags(fs, r.args)
		if r.wantHelp {
			if !errors.Is(err, flag.ErrHelp) {
				t.Errorf("%s: err = %v, want flag.ErrHelp", r.name, err)
			}
			continue
		}
		// oe is the typed error the parser must return.
		var oe *optionError
		if !errors.As(err, &oe) || *oe != r.want {
			t.Errorf("%s: err = %#v, want %+v", r.name, err, r.want)
		}
		if out.Len() != 0 {
			t.Errorf("%s: parser wrote %q", r.name, out.String())
		}
	}
	// Cover the general "needs a value" wording with a value-taking
	// flag (--report) given no value. "cdx version" only has --format,
	// which has its own sentence, so this uses the parser's flag spec.
	// out is the flag set's output; the parser must not write to it.
	var out bytes.Buffer
	// fs is a flag set with one value-taking flag, --report.
	fs, _ := newTestFlags(&out)
	_, err := parseFlags(fs, []string{"--report"})
	// oe is the typed error for a value-less --report.
	var oe *optionError
	// wantMsg is the general missing-value sentence, with --report quoted.
	wantMsg := "cdx: version: option \"--report\" needs a value.\nRun \"cdx version --help\" for options."
	if !errors.As(err, &oe) || flagErrorMessage(oe) != wantMsg || out.Len() != 0 {
		t.Fatalf("err=%v message=%q wrote %q, want %q", err, flagErrorMessage(oe), out.String(), wantMsg)
	}
}
