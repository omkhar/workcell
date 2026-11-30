// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package mutation

import (
	"path/filepath"
	"testing"
)

// TestMutantSetMatchesScorePolicy proves the registered mutant set and the
// reviewed expected_mutants count agree. The mutation lane only runs weekly or
// on approved-heavy-ci PRs, so a PR that adds or removes a mutant without
// updating the policy otherwise merges green and the next scheduled run fails
// on main with "mutant set changed".
func TestMutantSetMatchesScorePolicy(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	policyPath := filepath.Join(root, "policy", "mutation-score-policy.json")
	policy, err := LoadScorePolicy(policyPath)
	if err != nil {
		t.Fatalf("load %s: %v", policyPath, err)
	}
	registered := len(goHelperMutations) + len(rustMutations)
	if registered != policy.ExpectedMutants {
		t.Fatalf("policy/mutation-score-policy.json expects %d mutants, the harness registers %d (%d Go, %d Rust guard); update expected_mutants in the same change that adds or removes a mutant",
			policy.ExpectedMutants, registered, len(goHelperMutations), len(rustMutations))
	}
}
