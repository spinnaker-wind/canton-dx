// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package prepared

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// limitRef points to the documented limit that these tests accompany.
const limitRef = "docs/scenario-format.md (Explicit choice authorizers (unsupported limit))"

// authorizerExercise builds a valid consuming template exercise, or an interface
// exercise when iface is true, with the given node version label and any extra
// encoded fields. Field numbers come from the vendored prepared-transaction proto:
// 1 lf_version, 2 contract_id, 3 package_name, 4 template_id, 5 signatories,
// 6 stakeholders, 7 acting_parties, 8 interface_id, 9 choice_id, 11 consuming.
func authorizerExercise(version string, iface bool, extra ...fld) []byte {
	fs := []fld{
		str(1, version), str(2, "#0"), str(3, "iou"), sub(4, ident3("pkg1", "Iou", "Iou")),
		strs(5, "alice"), strs(6, "alice", "bob"), strs(7, "bob"),
	}
	if iface {
		fs = append(fs, sub(8, ident3("pkg1", "Iou", "IIou")))
	}
	fs = append(fs, str(9, "Transfer"), vint(11, 1))
	fs = append(fs, extra...)
	return node("0", v1node(3, msg(fs...)))
}

// TestDevLabelsRejected pins rejection of the literal transaction-serialization
// label "dev" and the Daml-LF language label "2.dev", on both the transaction and
// an Exercise node, under both hashing schemes. Explicit choice authorizers are
// an LF-dev feature. See docs/scenario-format.md,
// "Explicit choice authorizers (unsupported limit)".
func TestDevLabelsRejected(t *testing.T) {
	for _, schemeName := range []string{"V2", "V3"} {
		scheme := v2
		if schemeName == "V3" {
			scheme = v3
		}
		for _, label := range []string{"dev", "2.dev"} {
			for _, iface := range []bool{false, true} {
				name := fmt.Sprintf("%s/%s/interface=%t", schemeName, label, iface)
				t.Run(name+"/transaction", func(t *testing.T) {
					b := prepared(damlTx(label, []string{"0"}, authorizerExercise("2.1", iface)), metadata())
					tr, err := Decode(b, scheme)
					want := fmt.Sprintf("unsupported transaction version %q", label)
					if err == nil || tr != nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("Decode = (%v, %v), want nil tree and %q; see %s", tr != nil, err, want, limitRef)
					}
				})
				t.Run(name+"/node", func(t *testing.T) {
					b := prepared(damlTx("2.1", []string{"0"}, authorizerExercise(label, iface)), metadata())
					tr, err := Decode(b, scheme)
					want := fmt.Sprintf("unsupported lf_version %q", label)
					if err == nil || tr != nil || !strings.Contains(err.Error(), want) {
						t.Fatalf("Decode = (%v, %v), want nil tree and %q; see %s", tr != nil, err, want, limitRef)
					}
				})
			}
		}
	}
}

// TestAcceptedVersionLabelsAreExact pins the accepted version labels to exactly
// 2.1 and 2.2 under hashing schemes V2 and V3, plus 2 under V3 only. Extending
// this set requires rechecking the limit in docs/scenario-format.md,
// "Explicit choice authorizers (unsupported limit)".
func TestAcceptedVersionLabelsAreExact(t *testing.T) {
	var base []string
	for label, enabled := range allowedVersions {
		if !enabled {
			t.Errorf("allowedVersions[%q] = false, want only enabled labels", label)
		}
		base = append(base, label)
	}
	slices.Sort(base)
	if !slices.Equal(base, []string{"2.1", "2.2"}) {
		t.Fatalf("allowedVersions = %q, want [2.1 2.2]; see %s", base, limitRef)
	}

	candidates := []string{
		"", "0", "1", "1.1", "1.17", "1.dev", "2", "2.0", "2.1", "2.1.0", "2.2", "2.3",
		"2.4", "2.5", "2.5-rc1", "2.5-staging", "2.dev", "3", "3.0", "4",
		"dev", "V1", "V2", "V3", "VDev", "DEV", " 2.1", "2.1 ", "02", "9.9",
	}
	for _, v3Scheme := range []bool{false, true} {
		scheme := v2
		if v3Scheme {
			scheme = v3
		}
		var accepted []string
		for _, label := range candidates {
			want := label == "2.1" || label == "2.2" || (label == "2" && v3Scheme)
			got := versionAllowed(label, scheme)
			if got {
				accepted = append(accepted, label)
			}
			if got != want {
				t.Errorf("%s label %q: versionAllowed = %t, want %t; see %s", scheme, label, got, want, limitRef)
			}
			// Decode a full payload with this label on both the transaction and
			// the Exercise, and two mixed payloads that change only one of them.
			for _, pair := range [][2]string{{label, label}, {label, "2.1"}, {"2.1", label}} {
				b := prepared(damlTx(pair[0], []string{"0"}, authorizerExercise(pair[1], false)), metadata())
				tr, err := Decode(b, scheme)
				if want && (err != nil || tr == nil) {
					t.Errorf("%s transaction %q node %q: Decode error = %v, want accepted", scheme, pair[0], pair[1], err)
				}
				if !want && (err == nil || tr != nil) {
					t.Errorf("%s transaction %q node %q: decoded, want rejection; see %s", scheme, pair[0], pair[1], limitRef)
				}
			}
		}
		wantAccepted := []string{"2.1", "2.2"}
		if v3Scheme {
			wantAccepted = []string{"2", "2.1", "2.2"}
		}
		if !slices.Equal(accepted, wantAccepted) {
			t.Errorf("%s accepted %q, want %q", scheme, accepted, wantAccepted)
		}
	}
}

// TestExerciseUnknownFieldRejected is the fail-closed guard if upstream later
// adds an authorizers field to the prepared Exercise protobuf and Canton writes
// it: the current decoder must reject the payload instead of discarding the
// field. Field 100 is arbitrary and field 1001 is the number used for authorizers
// in Canton's internal LF Exercise definition. This does not detect authorizers
// that a preparer drops entirely. See docs/scenario-format.md,
// "Explicit choice authorizers (unsupported limit)".
func TestExerciseUnknownFieldRejected(t *testing.T) {
	for _, v3Scheme := range []bool{false, true} {
		scheme := v2
		if v3Scheme {
			scheme = v3
		}
		for _, iface := range []bool{false, true} {
			version := "2.1"
			if v3Scheme {
				version = "2"
			}
			good := prepared(damlTx(version, []string{"0"}, authorizerExercise(version, iface)), metadata())
			if tr, err := Decode(good, scheme); err != nil || tr == nil {
				t.Fatalf("%s interface=%t: control payload failed: %v", scheme, iface, err)
			}
			for _, field := range []int{100, 1001} {
				extra := str(protowire.Number(field), "dave")
				root := prepared(damlTx(version, []string{"0"}, authorizerExercise(version, iface, extra)), metadata())
				parent := node("0", v1node(3, msg(str(1, version), str(2, "#0"), str(3, "iou"),
					sub(4, ident3("pkg1", "Iou", "Iou")), strs(5, "alice"), strs(6, "alice"),
					strs(7, "alice"), str(9, "Parent"), str(12, "1"))))
				child := node("1", v1node(3, msg(str(1, version), str(2, "#1"), str(3, "iou"),
					sub(4, ident3("pkg1", "Iou", "Iou")), strs(5, "alice"), strs(6, "alice"),
					strs(7, "alice"), str(9, "Child"))))
				want := "unknown field in"
				for _, nested := range []bool{false, true} {
					b := root
					if nested {
						badChild := node("1", v1node(3, msg(str(1, version), str(2, "#1"), str(3, "iou"),
							sub(4, ident3("pkg1", "Iou", "Iou")), strs(5, "alice"), strs(6, "alice"),
							strs(7, "alice"), str(9, "Child"), extra)))
						control := prepared(damlTx(version, []string{"0"}, parent, child), metadata())
						if tr, err := Decode(control, scheme); err != nil || tr == nil {
							t.Fatalf("%s: nested control payload failed: %v", scheme, err)
						}
						b = prepared(damlTx(version, []string{"0"}, parent, badChild), metadata())
					}
					tr, err := Decode(b, scheme)
					if err == nil || tr != nil || !strings.Contains(err.Error(), want) || !strings.HasSuffix(err.Error(), ".Exercise") {
						t.Errorf("%s interface=%t nested=%t field=%d: Decode error = %v, want unknown field in Exercise; see %s",
							scheme, iface, nested, field, err, limitRef)
					}
				}
			}
		}
	}
}
