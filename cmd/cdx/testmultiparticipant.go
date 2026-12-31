// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"strconv"

	"github.com/spinnaker-wind/canton-dx/internal/ledger"
	"github.com/spinnaker-wind/canton-dx/internal/lifecycle"
	"github.com/spinnaker-wind/canton-dx/internal/runmodel"
	"github.com/spinnaker-wind/canton-dx/internal/runner"
)

// buildMultiParticipantDeps constructs per-participant runner seams from
// the booted multi-participant sandbox Env. Participant 0 uses env.Ledger
// and env.Ports.JSON; participants 1..N-1 use env.ExtraLedgers[i-1] and
// env.ExtraPorts[i-1].JSON.
func buildMultiParticipantDeps(
	parts []runmodel.Participant,
	env *lifecycle.Env,
	wantObserve bool,
	wantPrepare bool,
) (map[string]runner.ParticipantDeps, error) {
	if env == nil || env.Ledger == nil {
		return nil, errNoJSONPort
	}
	wantExtras := len(parts) - 1
	if len(env.ExtraLedgers) != wantExtras || len(env.ExtraPorts) != wantExtras {
		return nil, fmt.Errorf("multi-participant: expected %d extra participants from sandbox, got %d ledgers and %d port blocks",
			wantExtras, len(env.ExtraLedgers), len(env.ExtraPorts))
	}
	out := make(map[string]runner.ParticipantDeps, len(parts))
	for i, p := range parts {
		var client *ledger.Client
		var jsonPort int
		if i == 0 {
			client = env.Ledger
			jsonPort = env.Ports.JSON
		} else {
			client = env.ExtraLedgers[i-1]
			jsonPort = env.ExtraPorts[i-1].JSON
		}
		if client == nil || jsonPort <= 0 || jsonPort > 65535 {
			return nil, fmt.Errorf("multi-participant: participant %q has no usable JSON Ledger API port", p.Name)
		}
		pd := runner.ParticipantDeps{
			Ledger:       client,
			Uploader:     client,
			End:          client,
			KnownParties: client,
		}
		if wantObserve {
			baseURL := "http://127.0.0.1:" + strconv.Itoa(jsonPort)
			obs, err := newRunnerObserver(jsonDialer(baseURL))
			if err != nil {
				return nil, err
			}
			pd.Observer = obs
		}
		if wantPrepare {
			partEnv := &lifecycle.Env{Ledger: client}
			pd.Preparer = sandboxPreparerOf(partEnv)
		}
		out[p.Name] = pd
	}
	return out, nil
}
