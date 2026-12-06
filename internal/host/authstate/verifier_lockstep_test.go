// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package authstate

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var verifierRootPattern = regexp.MustCompile(`"\$\{REAL_HOME\}/([^"]+)"`)

// verifierProviderStateRoots returns the home-relative roots that
// host_provider_state_roots in scripts/verify-invariants.sh prints.
func verifierProviderStateRoots(t *testing.T, script string) []string {
	t.Helper()
	_, body, ok := strings.Cut(script, "\nhost_provider_state_roots() {\n")
	if !ok {
		t.Fatal("scripts/verify-invariants.sh has no host_provider_state_roots function")
	}
	body, _, ok = strings.Cut(body, "\n}\n")
	if !ok {
		t.Fatal("host_provider_state_roots has no closing brace")
	}
	roots := []string{}
	for _, match := range verifierRootPattern.FindAllStringSubmatch(body, -1) {
		roots = append(roots, match[1])
	}
	slices.Sort(roots)
	return roots
}

// The runtime denylist and the verifier's mount-source check must name the
// same host roots, or a root that one of them misses goes unchecked there.
func TestForbiddenCredentialSourceRootsMatchVerifier(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "verify-invariants.sh"))
	if err != nil {
		t.Fatal(err)
	}
	verifier := verifierProviderStateRoots(t, string(script))
	runtime := slices.Clone(forbiddenCredentialSourceRoots)
	slices.Sort(runtime)
	if !slices.Equal(verifier, runtime) {
		t.Fatalf("host_provider_state_roots in scripts/verify-invariants.sh = %q\nforbiddenCredentialSourceRoots = %q\nKeep the two lists the same", verifier, runtime)
	}
}

func TestVerifierProviderStateRootsParsesOnlyTheFunction(t *testing.T) {
	script := strings.Join([]string{
		`before() { printf '%s\n' "${REAL_HOME}/.outside-before"; }`,
		`host_provider_state_roots() {`,
		`  printf '%s\n' \`,
		`    "${REAL_HOME}/.b" \`,
		`    "${REAL_HOME}/.a"`,
		`}`,
		`after() { printf '%s\n' "${REAL_HOME}/.outside-after"; }`,
		``,
	}, "\n")
	if got, want := verifierProviderStateRoots(t, script), []string{".a", ".b"}; !slices.Equal(got, want) {
		t.Fatalf("roots = %q, want %q", got, want)
	}
}
