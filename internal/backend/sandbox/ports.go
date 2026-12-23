// Copyright 2026 The canton-dx Authors
// SPDX-License-Identifier: Apache-2.0

package sandbox

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

// BlockSize is the number of ports a sandbox binds.
const BlockSize = 6

// Ports is one sandbox's explicit port block.
type Ports struct {
	Ledger, Admin, SequencerPublic, SequencerAdmin, MediatorAdmin, JSON int
}

var (
	// ErrPorts: an invalid port block or allocator setting.
	ErrPorts = errors.New("sandbox: invalid ports")
	// ErrPortInUse: a port is bound before start or still bound after stop.
	ErrPortInUse = errors.New("sandbox: port in use")
)

var portFlags = [BlockSize]string{"--ledger-api-port", "--admin-api-port", "--sequencer-public-port",
	"--sequencer-admin-port", "--mediator-admin-port", "--json-api-port"}

// BlockAt returns base..base+5 in flag order (as S4's 18701–18706).
func BlockAt(base int) (Ports, error) {
	p := Ports{base, base + 1, base + 2, base + 3, base + 4, base + 5}
	return p, p.Validate()
}

// List returns the six ports in flag order.
func (p Ports) List() []int {
	return []int{p.Ledger, p.Admin, p.SequencerPublic, p.SequencerAdmin, p.MediatorAdmin, p.JSON}
}

// Validate checks every port is in 1024..65535 and all six differ.
func (p Ports) Validate() error {
	seen := map[int]bool{}
	for _, v := range p.List() {
		if v < 1024 || v > 65535 || seen[v] {
			return fmt.Errorf("%w: %v (need six distinct ports in 1024..65535)", ErrPorts, p.List())
		}
		seen[v] = true
	}
	return nil
}

// Overlaps reports whether p and q share any port.
func (p Ports) Overlaps(q Ports) bool {
	for _, a := range p.List() {
		for _, b := range q.List() {
			if a == b {
				return true
			}
		}
	}
	return false
}

func (p Ports) flags() []string {
	out := make([]string, 0, 2*BlockSize)
	for i, v := range p.List() {
		out = append(out, portFlags[i], strconv.Itoa(v))
	}
	return out
}

// Allocator hands out disjoint blocks base, base+stride, ... and is
// safe for concurrent use. It does not probe the OS; Start does.
type Allocator struct {
	mu                 sync.Mutex
	base, stride, next int
}

// NewAllocator needs stride >= BlockSize so blocks cannot overlap.
func NewAllocator(base, stride int) (*Allocator, error) {
	if stride < BlockSize {
		return nil, fmt.Errorf("%w: stride %d < %d", ErrPorts, stride, BlockSize)
	}
	if _, err := BlockAt(base); err != nil {
		return nil, err
	}
	return &Allocator{base: base, stride: stride}, nil
}

// Next returns the next block, or ErrPorts past 65535.
func (a *Allocator) Next() (Ports, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, err := BlockAt(a.base + a.next*a.stride)
	if err == nil {
		a.next++
	}
	return p, err
}

// CheckFree returns ErrPortInUse naming each port that cannot be bound
// on 127.0.0.1. Free is only a snapshot; Start uses reserve instead.
func CheckFree(ports []int) error {
	release, err := reserve(ports)
	if err == nil {
		release()
	}
	return err
}

// reserve binds every port on 127.0.0.1 and holds the listeners until
// release is called (Start releases just before exec). Busy ports are
// retried for ~200 ms: a concurrent probe's listener can live on
// briefly in a sibling's fork-to-exec window.
func reserve(ports []int) (release func(), err error) {
	var held []net.Listener
	release = func() {
		for _, l := range held {
			_ = l.Close()
		}
		held = nil
	}
	busy := ports
	for try := 0; try < 5 && len(busy) > 0; try++ {
		if try > 0 {
			time.Sleep(50 * time.Millisecond)
		}
		var still []int
		for _, p := range busy {
			l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
			if err != nil {
				still = append(still, p)
				continue
			}
			held = append(held, l)
		}
		busy = still
	}
	if len(busy) > 0 {
		release()
		return nil, fmt.Errorf("%w: %v", ErrPortInUse, busy)
	}
	return release, nil
}
