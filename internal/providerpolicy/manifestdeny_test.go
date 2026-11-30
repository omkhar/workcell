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
		{[]string{"--zz-new-option"}, true}, {[]string{"--zz-new-option", "value"}, true}, {[]string{"--zz-new-option=value"}, true}, {[]string{"-Z"}, true},
		// A word that only starts like the option is prompt text.
		{[]string{"--zz-new-option is a word"}, false}, {[]string{"--zz-new-options"}, false}, {[]string{"-z"}, false}, {[]string{"-"}, false},
	}
	cases := map[string][]form{
		// commander and clap compare long names exactly.
		// commander reads -pZ as -p -Z, and -nZoe as the name Zoe.
		"claude": {{[]string{"-Zvalue"}, true}, {[]string{"-pZ"}, true}, {[]string{"-cpZ"}, true}, {[]string{"-nZoe"}, false}, {[]string{"-dZ"}, false}, {[]string{"--ZZ-NEW-OPTION"}, false}, {[]string{"--", "--zz-new-option"}, false}, {[]string{"--model", "x", "--zz-new-option"}, true}},
		// clap reads -hZ as -h -Z, and -mZ as the model Z. The managed profile
		// check runs before the deny list, which names -p and --profile.
		"codex": {{[]string{"-p=strict"}, false}, {[]string{"-p", "strict", "exec", "hi"}, false}, {[]string{"--profile", "strict"}, false}, {[]string{"-Zvalue"}, true}, {[]string{"-hZ"}, true}, {[]string{"-mZ"}, false}, {[]string{"-oZ.txt"}, false}, {[]string{"--ZZ-NEW-OPTION"}, false}, {[]string{"--", "--zz-new-option"}, false}, {[]string{"exec", "--zz-new-option", "hi"}, true}},
		// The Copilot policy compares long names in lowercase. Its reviewed
		// check already refuses bundled short options such as -Zvalue.
		"copilot": {{[]string{"--ZZ-NEW-OPTION"}, true}, {[]string{"--Zz-New-Option=1"}, true}, {[]string{"sessions", "--zz-new-option"}, true}},
		// yargs reads the camel-case and dashless spellings and short groups.
		"gemini": {
			{[]string{"-Zvalue"}, true}, {[]string{"--zzNewOption"}, true}, {[]string{"--zz-newoption=1"}, true}, {[]string{"--ZZ-NEW-OPTION"}, true},
			// yargs-parser 21 reads -mZ and -=Z as two options, and -m=Z as the model Z.
			{[]string{"-dZ"}, true}, {[]string{"-mZ"}, true}, {[]string{"-pZ", "hi"}, true}, {[]string{"-=Z"}, true}, {[]string{"-m=Z"}, false}, {[]string{"-m.Z"}, false}, {[]string{"--", "--zz-new-option"}, false},
			// yargs reads --no-NAME as NAME=false.
			{[]string{"--no-zz-new-option"}, true}, {[]string{"--No-ZzNewOption=1"}, true}, {[]string{"--nozz-new-option"}, false},
			// yargs reads --NAME.SUB as NAME, --Z as -Z, and drops each _ of a dashed name.
			{[]string{"--zz-new-option.sub"}, true}, {[]string{"--zzNewOption.sub=1"}, true}, {[]string{"--no-zz-new-option.sub"}, true}, {[]string{"--Z"}, true}, {[]string{"--Z.x"}, true},
			{[]string{"--zz-new-options.sub"}, false}, {[]string{"--model=zz-new-option.sub"}, false}, {[]string{"--no-Z.x"}, true}, {[]string{"--zz-new-option_"}, true},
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
