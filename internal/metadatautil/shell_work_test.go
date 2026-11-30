// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"runtime"
	"strings"
	"testing"
)

// shellWork is the work one call does, counted rather than timed, so it reads
// the same on every machine and in every run: the bytes the shell readers
// scan (shellScanned), and the heap objects and bytes the call allocates,
// which count work outside those readers too.
type shellWork struct {
	scanned, allocations, bytes uint64
}

// measureShellWork returns the work run does. The tests that call it do not
// run in parallel, so no other test's work lands in the counts.
func measureShellWork(run func()) shellWork {
	var before, after runtime.MemStats
	scanned := shellScanned.Load()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return shellWork{
		scanned:     shellScanned.Load() - scanned,
		allocations: after.Mallocs - before.Mallocs,
		bytes:       after.TotalAlloc - before.TotalAlloc,
	}
}

// linearWorkRatio is the most a measure may grow for four times the text:
// work linear in the text grows about four times, quadratic work sixteen.
const linearWorkRatio = 8

// RequireLinearShellWork measures the call prepare returns for n and for 4n,
// after one call for n that builds whatever is built once, and fails t when
// any measure for 4n exceeds linearWorkRatio times the measure for n. Every
// measure is a count, so the outcome does not depend on the machine's speed
// or load. The race detector allocates for many calls that otherwise
// allocate nothing, which hides much of a quadratic allocation, so under
// -race only the bytes scanned count. Neither measure sees a loop that
// neither scans through a counted reader nor allocates.
func RequireLinearShellWork(t *testing.T, call string, n int, prepare func(n int) func()) {
	t.Helper()
	prepare(n)()
	small := measureShellWork(prepare(n))
	large := measureShellWork(prepare(4 * n))
	type measure struct {
		name         string
		small, large uint64
	}
	measures := []measure{{"bytes scanned by the shell readers", small.scanned, large.scanned}}
	if !raceEnabled {
		measures = append(measures, measure{"heap allocations", small.allocations, large.allocations}, measure{"heap bytes allocated", small.bytes, large.bytes})
	}
	for _, each := range measures {
		switch ratio := float64(each.large) / float64(max(each.small, 1)); {
		case each.small == 0:
			t.Errorf("%s counted no %s at %d, so it cannot show how the work grows", call, each.name, n)
		case ratio > linearWorkRatio:
			t.Errorf("%s took %d %s at %d and %d at %d, %.1f times for four times the text, more than %d",
				call, each.small, each.name, n, each.large, 4*n, ratio, linearWorkRatio)
		}
	}
}

// TestEveryShellCommandStaysWithinItsReadBound reads chains of nested evals,
// each of which reads the rest of the chain again as a script, so a chain of
// n evals is read in work quadratic in n until the read budget runs out and
// the reader fails closed. The bytes scanned must stay within a bound linear
// in the script at every length, written here rather than taken from
// shellReadLimit, so a budget that stops being linear fails too. Today a
// chain of some hundreds of evals runs the budget out, and the bytes scanned
// then come to about half of this bound.
func TestEveryShellCommandStaysWithinItsReadBound(t *testing.T) {
	for name, shape := range map[string]func(n int) string{
		"command eval": func(n int) string { return strings.Repeat("command eval ", n) + "true\n" },
		"eval":         func(n int) string { return strings.Repeat("eval ", n) + "true\n" },
	} {
		t.Run(name, func(t *testing.T) {
			for n := 16; n <= 1<<14; n *= 4 {
				script := shape(n)
				work := measureShellWork(func() { EveryShellCommand(script) })
				if bound := uint64(64*len(script) + 1<<20); work.scanned > bound {
					t.Fatalf("EveryShellCommand() scanned %d bytes for %d nested evals, more than the linear bound of %d", work.scanned, n, bound)
				}
			}
		})
	}
}
