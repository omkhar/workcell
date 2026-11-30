// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"runtime"
	"strings"
	"testing"
)

// shellWork is the work one call does, counted rather than timed, so it reads
// the same on every machine and in every run: the bytes shellWords scans,
// where every shell reader tokenizes, and the heap objects and bytes the call
// allocates, which count work outside the tokenizer too.
type shellWork struct {
	scanned, allocations, bytes uint64
}

// measureShellWork returns the work run does. The tests that call it do not
// run in parallel, so no other test's work lands in the counts.
func measureShellWork(run func()) shellWork {
	var before, after runtime.MemStats
	scanned := shellWordsScanned.Load()
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return shellWork{
		scanned:     shellWordsScanned.Load() - scanned,
		allocations: after.Mallocs - before.Mallocs,
		bytes:       after.TotalAlloc - before.TotalAlloc,
	}
}

// linearWorkRatio is the most a measure may grow for four times the text:
// work linear in the text grows about four times, quadratic work sixteen.
// quadraticWorkRatio is the most a measure known to grow quadratically may
// grow, so growth past quadratic, cubic's 64 times, still fails.
const (
	linearWorkRatio    = 8
	quadraticWorkRatio = 32
)

// RequireLinearShellWork measures the call prepare returns for n and for 4n,
// after one call for n that builds whatever is built once, and fails t when
// any measure for 4n exceeds linearWorkRatio times the measure for n. Every
// measure is a count, so the outcome does not depend on the machine's speed
// or load. quadraticBytes, when it is not empty, says why the call's
// allocated bytes are known to grow quadratically, and they may then grow up
// to quadraticWorkRatio times; the tokenizer bytes and the allocations must
// stay linear regardless. How much of a quadratic shows depends on the build:
// -race allocates more for each call, so it dilutes the quadratic share.
func RequireLinearShellWork(t *testing.T, call string, n int, prepare func(n int) func(), quadraticBytes string) {
	t.Helper()
	prepare(n)()
	small := measureShellWork(prepare(n))
	large := measureShellWork(prepare(4 * n))
	for _, measure := range []struct {
		name         string
		small, large uint64
		reason       string
	}{
		{"bytes scanned by shellWords", small.scanned, large.scanned, ""},
		{"heap allocations", small.allocations, large.allocations, ""},
		{"heap bytes allocated", small.bytes, large.bytes, quadraticBytes},
	} {
		switch ratio := float64(measure.large) / float64(max(measure.small, 1)); {
		case measure.small == 0:
			t.Errorf("%s counted no %s at %d, so it cannot show how the work grows", call, measure.name, n)
		case measure.reason == "" && ratio > linearWorkRatio:
			t.Errorf("%s took %d %s at %d and %d at %d, %.1f times for four times the text, more than %d",
				call, measure.small, measure.name, n, measure.large, 4*n, ratio, linearWorkRatio)
		case ratio > quadraticWorkRatio:
			t.Errorf("%s took %d %s at %d and %d at %d, %.1f times for four times the text, more than %d, worse than the known quadratic growth (%s)",
				call, measure.small, measure.name, n, measure.large, 4*n, ratio, quadraticWorkRatio, measure.reason)
		}
	}
}

// TestEveryShellCommandStaysWithinItsReadBound reads chains of nested evals,
// each of which reads the rest of the chain again as a script, so a chain of
// n evals is read in work quadratic in n until the read budget runs out and
// the reader fails closed. The bytes shellWords scans must stay within that
// budget at every length, so the bound holds the work linear in the script
// past it. Today a chain of some hundreds of evals runs the budget out, and
// the bytes scanned then come to about half of it.
func TestEveryShellCommandStaysWithinItsReadBound(t *testing.T) {
	for name, shape := range map[string]func(n int) string{
		"command eval": func(n int) string { return strings.Repeat("command eval ", n) + "true\n" },
		"eval":         func(n int) string { return strings.Repeat("eval ", n) + "true\n" },
	} {
		t.Run(name, func(t *testing.T) {
			for n := 16; n <= 1<<14; n *= 4 {
				script := shape(n)
				work := measureShellWork(func() { EveryShellCommand(script) })
				if limit := uint64(shellReadLimit(script)); work.scanned > limit {
					t.Fatalf("EveryShellCommand() scanned %d bytes for %d nested evals, more than its read bound of %d", work.scanned, n, limit)
				}
			}
		})
	}
}
