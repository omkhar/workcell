// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import (
	"regexp"
	"slices"
	"strings"
)

// manifestDenied reports whether arg is an option that deny, the generated
// manifest [flags] deny list of a certified adapter, names. The provider
// refresh adds each new CLI option to that list, so the reviewed policies
// refuse it with no hand edit (see metadatautil.ReconcileFlagInventory).
//
// fold maps a long option name to the spelling that the provider parser
// compares; a one-letter name also meets its short entry (yargs reads --Z as
// -Z). A one-dash argument is a group of short options (see shortGroupDenied),
// or a two-letter short option with its attached value. shown is the text
// that the refusal names: the option name without its attached value.
func manifestDenied(deny []string, arg string, fold func(string) string, shorts string) (shown string, denied bool) {
	if len(arg) < 2 || arg[0] != '-' {
		return "", false
	}
	if strings.HasPrefix(arg, "--") {
		name := beforeEqual(arg)
		folded := fold(name)
		for _, entry := range deny {
			if strings.HasPrefix(entry, "--") && fold(entry) == folded || len(folded) == 3 && strings.EqualFold(entry, folded[1:]) {
				if strings.Contains(arg, "=") {
					return name, true
				}
				return arg, true
			}
		}
		return "", false
	}
	for _, entry := range deny {
		if len(entry) == 3 && entry[1] != '-' && strings.HasPrefix(arg, entry) {
			return entry, true
		}
	}
	return shortGroupDenied(deny, arg, shorts)
}

// exactName is the fold of a parser that compares option names exactly.
func exactName(name string) string { return name }

// shortGroupDenied reports whether a one-dash argument bundles a short option
// that deny names. commander and clap read -pZ as -p and -Z when -p takes no
// value. The scan reads the group while each option is in boolShorts, the
// reviewed short options that take no value. Any other option ends the scan:
// a value-taking option takes the rest of the group as its value, and the
// parser refuses an option that it does not know.
func shortGroupDenied(deny []string, arg, boolShorts string) (shown string, denied bool) {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return "", false
	}
	for i := 1; i < len(arg); i++ {
		if entry := "-" + arg[i:i+1]; slices.Contains(deny, entry) {
			return entry, true
		}
		if strings.IndexByte(boolShorts, arg[i]) < 0 {
			break
		}
	}
	return "", false
}

// yargsShortGroupDenied reports whether deny names a short option that
// yargs-parser 21 reads in a one-dash argument: each letter, also after one
// that takes a value (-mZ sets Z), up to a letter that an ASCII byte outside
// the JavaScript \w class follows. That letter takes the rest as its value
// (-m=Z). yargs also stops before a non-ASCII character; the scan reads on.
func yargsShortGroupDenied(deny []string, arg string) bool {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return false
	}
	for i := 1; i < len(arg); i++ {
		if slices.Contains(deny, "-"+arg[i:i+1]) {
			return true
		}
		if i+1 < len(arg) && yargsGroupEndRE.MatchString(arg[i+1:]) {
			return false
		}
	}
	return false
}

// yargsGroupEndRE matches a leading ASCII byte outside \w, the same ASCII class
// in Go and JavaScript.
var yargsGroupEndRE = regexp.MustCompile(`^[^\w\x80-\x{10FFFF}]`)
