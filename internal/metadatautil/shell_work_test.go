// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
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

// linearWorkRuns is how many times RequireLinearShellWork measures each size.
// The heap counts are for the whole process, so an allocation of the runtime
// or of another goroutine during a run adds to them; such noise only adds, and
// the least of several runs drops it. One run in about a hundred took some
// 37 KB more, which put a linear walk over linearWorkRatio.
const linearWorkRuns = 5

// minShellWork measures run linearWorkRuns times and keeps the least value of
// each measure.
func minShellWork(run func()) shellWork {
	least := measureShellWork(run)
	for range linearWorkRuns - 1 {
		work := measureShellWork(run)
		least.scanned = min(least.scanned, work.scanned)
		least.allocations = min(least.allocations, work.allocations)
		least.bytes = min(least.bytes, work.bytes)
	}
	return least
}

// RequireLinearShellWork measures the call prepare returns for n and for 4n,
// after one call for n that builds whatever is built once, and fails t when
// any measure for 4n exceeds linearWorkRatio times the measure for n. Each
// measure is the least of linearWorkRuns runs. Every measure is a count, so
// the outcome does not depend on the machine's speed or load. The race detector allocates for many calls that otherwise
// allocate nothing, which hides much of a quadratic allocation, so under
// -race only the bytes scanned count. Neither measure sees a loop that
// neither scans through a counted reader nor allocates.
func RequireLinearShellWork(t *testing.T, call string, n int, prepare func(n int) func()) {
	t.Helper()
	prepare(n)()
	small := minShellWork(prepare(n))
	large := minShellWork(prepare(4 * n))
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

// helperShapes are scripts whose helpers ShellInvocations walks at each call:
// helpers that each call the next twice, a helper of many calls called many
// times, the same call written many times in a helper called many times, and
// helpers that each hand the next their words twice.
var helperShapes = map[string]func(n int) string{
	"called twice at each level": func(n int) string {
		var script strings.Builder
		for level := 1; level <= n; level++ {
			fmt.Fprintf(&script, "f%d() {\n  f%d a\n  f%d b\n}\n", level, level+1, level+1)
		}
		return script.String() + "f1 x\nrun-me\n"
	},
	"many calls called many times": func(n int) string {
		var script strings.Builder
		script.WriteString("f() {\n")
		for call := range n {
			fmt.Fprintf(&script, "  g%d\n", call)
		}
		return script.String() + "}\n" + strings.Repeat("f\n", n) + "run-me\n"
	},
	"one call written many times": func(n int) string {
		return "g() {\n  true\n}\nf() {\n" + strings.Repeat("  g a\n", n) + "}\n" + strings.Repeat("f\n", n) + "run-me\n"
	},
	"words doubled at each level": func(n int) string {
		var script strings.Builder
		for level := 1; level <= n; level++ {
			fmt.Fprintf(&script, "f%d() {\n  f%d \"$@\" \"$@\"\n}\n", level, level+1)
		}
		return script.String() + "f1 x\nrun-me\n"
	},
}

// TestShellInvocationsWalksHelpersInLinearWork counts the work of the helper
// walks at two sizes. A walk reads a helper two callers reach once, not once
// per path, so helpers that call the next twice cost linear work in their
// depth, which stays under helperPathBound here; and every walk is charged to
// one budget linear in the script, so a helper of many calls called many
// times costs linear work too. Words doubled at each level grow past any
// linear count well before the budget's floor, and
// TestShellInvocationsStaysWithinItsWalkBound bounds them instead.
func TestShellInvocationsWalksHelpersInLinearWork(t *testing.T) {
	for name, n := range map[string]int{"called twice at each level": 4, "many calls called many times": 1024, "one call written many times": 1024} {
		t.Run(name, func(t *testing.T) {
			RequireLinearShellWork(t, "ShellInvocations()", n, func(n int) func() {
				script := helperShapes[name](n)
				return func() { ShellInvocations(script, "run-me") }
			})
		})
	}
}

// TestShellInvocationsStaysWithinItsWalkBound walks each helper shape at sizes
// from a few levels to past every bound. The heap bytes must stay within a
// bound linear in the script, written here rather than taken from the walk's
// budget, so a budget that stops being linear fails too; a short script proves
// its call, and a walk past the budget proves no call after it, the barrier
// the reader stops at when it cannot finish a walk.
func TestShellInvocationsStaysWithinItsWalkBound(t *testing.T) {
	for name, shape := range helperShapes {
		t.Run(name, func(t *testing.T) {
			for n := 4; n <= 4096; n *= 4 {
				script := shape(n)
				var found []Invocation
				work := measureShellWork(func() { found = ShellInvocations(script, "run-me") })
				if bound := uint64(64 * (64*len(script) + 1<<20)); !raceEnabled && work.bytes > bound {
					t.Fatalf("ShellInvocations() allocated %d bytes at %d, more than the linear bound of %d", work.bytes, n, bound)
				}
				if proved := len(found) == 1; n == 4 && !proved {
					t.Fatalf("ShellInvocations() proved %d calls at %d, want the one call", len(found), n)
				}
			}
			past := shape(4096)
			if found := ShellInvocations(past, "run-me"); len(found) != 0 {
				t.Fatalf("ShellInvocations() proved %v past its bounds, want no call", found)
			}
		})
	}
}

// TestShellInvocationsWalkKeepsThePathBound reaches one helper twice in one
// walk, first one call from the top and then two, where the helper starts a
// chain of calls. A chain whose last call sits at helperPathBound from the
// second reach is a barrier there, though the first reach cleared it one call
// higher, so a helper cleared higher up must not clear it lower down; a chain
// one call shorter stays inside the bound and proves the call after it.
func TestShellInvocationsWalkKeepsThePathBound(t *testing.T) {
	for links, want := range map[int]int{helperPathBound - 3: 1, helperPathBound - 2: 0} {
		script := "f() {\n  k0\n  a\n}\na() {\n  k0\n}\n"
		for link := range links {
			script += fmt.Sprintf("k%d() {\n  k%d\n}\n", link, link+1)
		}
		if found := ShellInvocations(script+"f\nrun-me\n", "run-me"); len(found) != want {
			t.Errorf("ShellInvocations() after a chain of %d calls proved %d calls, want %d", links, len(found), want)
		}
	}
}
