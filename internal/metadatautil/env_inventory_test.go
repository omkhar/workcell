// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestParseBundleEnv covers each read form, and shows that each use of
// process.env that no rule reads, or that hands out the whole of it, is a
// dynamic entry.
func TestParseBundleEnv(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ src, want string }{
		// A case per kind of rule; the extractor cases change holds a case per
		// read form and per fail-closed rule.
		{`const a = process.env.DIRECT_DOT;`, "name DIRECT_DOT"},
		{`const b = process2.env["DIRECT_BRACKET"];`, "name DIRECT_BRACKET"},
		{`if ("IN_CHECK" in process.env) {}`, "name IN_CHECK"},
		{`if (Object.hasOwn(process.env, "HAS_OWN")) {}`, "name HAS_OWN"},
		{`const c = env2.ALIAS_NAME;`, "name ALIAS_NAME"},
		{"const f = readFileFromEnv(`SIGNAL_${signal}_ENDPOINT`);", "family SIGNAL_*_ENDPOINT"},
		{`const KEY_CONST = "FROM_CONST"; process.env[KEY_CONST];`, "name FROM_CONST"},
		{"const p = process; x = f(p);", "dynamic p handed out"},
	} {
		var got []string
		for _, entry := range ParseBundleEnv(tc.src) {
			got = append(got, entry.Kind+" "+entry.Key)
		}
		if absent, ok := strings.CutPrefix(tc.want, "!"); ok == slices.Contains(got, absent) {
			t.Errorf("ParseBundleEnv(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
	for _, src := range []string{`if (typeof process.env === "object") {}`, `x = "put it in your .env file";`, `x = obj.env2;`, `x = process["argv"];`, `const d = env.notAnEnvName;`, `const j = processEnv.ProcessEnvName;`, "typeof // c\n process.env;", `x = "spawn the process, then exit";`, `x = { process: 1 }; if (process) {}`, `class C { #process; }`, `x = process === y && q[process.pid];`} {
		if got := ParseBundleEnv(src); len(got) != 0 {
			t.Errorf("ParseBundleEnv(%q) = %v, want no entries", src, got)
		}
	}
	// Each use counts, so a new use behind a dynamic key changes its entry.
	var counts []string
	for _, entry := range ParseBundleEnv(strings.Repeat(`a = process.env; const {env: c} = process; process[k]; for (k in process.env); Object.keys(process.env); process.env[x.y]; getEnv(`+"`${k}`"+`); p = process; p[k]; process.env.has(n); `, 2)) {
		counts = append(counts, fmt.Sprint(entry.Key, " ", entry.Count))
	}
	if want := "= process.env ; 2,Object.keys(process.env) 2,getEnv(`${k}`) 2,in process.env 2,p[...] 2,process handed out 2,process.env.has 2,process[...] 2,x.y 2,{env} = process 2"; strings.Join(counts, ",") != want {
		t.Errorf("ParseBundleEnv() counts = %q, want %q", counts, want)
	}
}
