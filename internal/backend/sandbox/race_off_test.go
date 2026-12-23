// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

//go:build !race

package sandbox

// raceScale loosens test wait bounds under -race.
const raceScale = 1
