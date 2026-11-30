// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"strings"
	"testing"
)

// TestLaneGatesFailsClosedPastTheNestingLimit reads the gates of a call
// nested to laneNestingLimit and one level past it. LaneScripts never reaches
// laneGates with the second, since laneReadable refuses it first, so this
// reads laneGates alone: past the limit it gates no command.
func TestLaneGatesFailsClosedPastTheNestingLimit(t *testing.T) {
	for _, depth := range []int{laneNestingLimit, laneNestingLimit + 1} {
		body := strings.Repeat("{\n", depth) + "scripts/x.sh\ntrue\n" + strings.Repeat("}\n", depth) + "true\n"
		gated, _ := laneGates(body, true, true, nil, len(body)).find([]string{"scripts/x.sh"})
		if want := depth <= laneNestingLimit; gated != want {
			t.Errorf("laneGates() of a call nested %d deep gates it: %v, want %v", depth, gated, want)
		}
	}
}

// TestLaneStepContextsKeepTheirOwnEnvWrites reads the GITHUB_ENV writes two
// contexts see when both follow one context, which LaneScripts never does:
// each sees its own step's write, in any case, and neither the other's.
func TestLaneStepContextsKeepTheirOwnEnvWrites(t *testing.T) {
	write := func(name string) workflowStep { return workflowStep{Run: "echo \"" + name + "=1\" >> \"$GITHUB_ENV\""} }
	start := laneStepContext{}.next(write("A"))
	first, second := start.next(write("B")), start.next(write("C"))
	third := first.next(write("D"))
	for _, each := range []struct {
		name    string
		context laneStepContext
		want    map[string]bool
	}{
		{"start", start, map[string]bool{"a": true, "B": false, "C": false, "D": false}},
		{"first", first, map[string]bool{"A": true, "b": true, "C": false, "D": false}},
		{"second", second, map[string]bool{"A": true, "B": false, "c": true, "D": false}},
		{"third", third, map[string]bool{"A": true, "B": true, "C": false, "d": true}},
	} {
		for name, want := range each.want {
			if got := each.context.envWritten(name); got != want {
				t.Errorf("the %s context reads %s written: %v, want %v", each.name, name, got, want)
			}
		}
	}
}
