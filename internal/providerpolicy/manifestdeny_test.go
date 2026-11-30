// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// withDeny returns a copy of Adapters in which certified adapter id also
// denies extra, as a provider refresh that denies new CLI options writes it.
func withDeny(id string, extra ...string) map[string]Adapter {
	adapters := maps.Clone(Adapters)
	a := adapters[id]
	a.Deny = append(slices.Clone(a.Deny), extra...)
	adapters[id] = a
	return adapters
}

// TestCertifiedPoliciesRefuseGeneratedDenyEntries proves that each certified
// policy refuses an option that only the generated manifest deny list names,
// in each form that the provider parser reads, and that the same arguments
// pass without the entry, so the deny list is what refuses them.
func TestCertifiedPoliciesRefuseGeneratedDenyEntries(t *testing.T) {
	t.Parallel()
	type form struct {
		args   []string
		denied bool
	}
	common := []form{
		{[]string{"--zz-new-option"}, true},
		{[]string{"--zz-new-option", "value"}, true},
		{[]string{"--zz-new-option=value"}, true},
		{[]string{"-Z"}, true},
		// A word that only starts like the option is prompt text.
		{[]string{"--zz-new-option is a word"}, false},
		{[]string{"--zz-new-options"}, false},
		{[]string{"-z"}, false},
		{[]string{"-"}, false},
	}
	cases := map[string][]form{
		// commander and clap compare long names exactly.
		// commander reads -pZ as -p -Z, and -nZoe as the name Zoe.
		"claude": {{[]string{"-Zvalue"}, true}, {[]string{"-pZ"}, true}, {[]string{"-cpZ"}, true}, {[]string{"-nZoe"}, false}, {[]string{"-dZ"}, false}, {[]string{"--ZZ-NEW-OPTION"}, false}, {[]string{"--", "--zz-new-option"}, false}, {[]string{"--model", "x", "--zz-new-option"}, true}},
		// clap reads -hZ as -h -Z, and -mZ as the model Z.
		"codex": {{[]string{"-Zvalue"}, true}, {[]string{"-hZ"}, true}, {[]string{"-mZ"}, false}, {[]string{"-oZ.txt"}, false}, {[]string{"--ZZ-NEW-OPTION"}, false}, {[]string{"--", "--zz-new-option"}, false}, {[]string{"exec", "--zz-new-option", "hi"}, true}},
		// The Copilot policy compares long names in lowercase. Its reviewed
		// check already refuses bundled short options such as -Zvalue.
		"copilot": {{[]string{"--ZZ-NEW-OPTION"}, true}, {[]string{"--Zz-New-Option=1"}, true}, {[]string{"sessions", "--zz-new-option"}, true}},
		// yargs reads the camel-case and dashless spellings and short groups.
		"gemini": {
			{[]string{"-Zvalue"}, true}, {[]string{"--zzNewOption"}, true}, {[]string{"--zz-newoption=1"}, true}, {[]string{"--ZZ-NEW-OPTION"}, true},
			{[]string{"-dZ"}, true}, {[]string{"-mZ"}, false}, {[]string{"--", "--zz-new-option"}, false},
			// yargs reads --no-NAME as NAME=false.
			{[]string{"--no-zz-new-option"}, true}, {[]string{"--No-ZzNewOption=1"}, true}, {[]string{"--nozz-new-option"}, false},
			// yargs reads --NAME.SUB as the key NAME (dot notation).
			{[]string{"--zz-new-option.sub"}, true}, {[]string{"--zzNewOption.sub=1"}, true}, {[]string{"--no-zz-new-option.sub"}, true},
			{[]string{"--zz-new-options.sub"}, false}, {[]string{"--model=zz-new-option.sub"}, false},
		},
	}
	for id, extra := range cases {
		adapters := withDeny(id, "--zz-new-option", "-Z")
		for _, f := range append(slices.Clone(common), extra...) {
			err := Check(id, f.args, Session{}, adapters)
			if got := err != nil; got != f.denied {
				t.Errorf("%s %q with the extra deny entries: refused=%v (%v), want %v", id, f.args, got, err, f.denied)
			}
			if f.denied {
				if err := Check(id, f.args, Session{}, Adapters); err != nil {
					t.Errorf("%s %q without the extra deny entries: %v, want a pass (negative control)", id, f.args, err)
				}
			}
		}
	}
}

// TestCodexManagedProfileSurvivesTheGeneratedDenyList keeps the reviewed
// Codex profile check ahead of the manifest deny list, which names -p and
// --profile.
func TestCodexManagedProfileSurvivesTheGeneratedDenyList(t *testing.T) {
	t.Parallel()
	for _, deny := range []string{"-p", "--profile"} {
		if !slices.Contains(Adapters["codex"].Deny, deny) {
			t.Fatalf("codex manifest deny list lost %s; this test no longer covers it", deny)
		}
	}
	for _, args := range [][]string{{"--profile", "strict"}, {"-pstrict"}, {"-p=strict"}, {"--profile=strict"}, {"-p", "strict", "exec", "hi"}} {
		if err := Check("codex", args, Session{}, Adapters); err != nil {
			t.Errorf("codex %q: %v, want a pass", args, err)
		}
	}
	if err := Check("codex", []string{"--profile", "breakglass"}, Session{}, Adapters); err == nil || !strings.Contains(err.Error(), "--profile") {
		t.Errorf("codex --profile breakglass: %v, want a --profile refusal", err)
	}
}

// TestGeminiPolicyReadsDotNotation: yargs reads --NAME.SUB as the key NAME,
// so the reviewed Gemini checks see the key before the dot.
func TestGeminiPolicyReadsDotNotation(t *testing.T) {
	t.Parallel()
	for args, refused := range map[string]bool{"--yolo.x": true, "--allowed-tools.x=1": true, "--approval-mode.x yolo": true, "--model.x=gemini": false} {
		if err := Check("gemini", strings.Fields(args), Session{}, Adapters); (err != nil) != refused {
			t.Errorf("gemini %s: %v, want refused=%v", args, err, refused)
		}
	}
}
