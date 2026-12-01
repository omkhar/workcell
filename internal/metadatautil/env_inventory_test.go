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
		// One case per read form and per fail-closed rule; the cases of each
		// review round are in the extractor cases change.
		{`const a = process.env.DIRECT_DOT;`, "name DIRECT_DOT"},
		{`const b = process2.env["DIRECT_BRACKET"];`, "name DIRECT_BRACKET"},
		{`if ("IN_CHECK" in process.env) {}`, "name IN_CHECK"},
		{`if (Object.hasOwn(process.env, "HAS_OWN")) {}`, "name HAS_OWN"},
		{`const { DESTRUCTURED, OTHER: renamed } = process.env;`, "name OTHER"},
		{`const c = env2.ALIAS_NAME;`, "name ALIAS_NAME"},
		{`const e = (0, core_1.getStringFromEnv)("HELPER_NAME");`, "name HELPER_NAME"},
		{"const f = readFileFromEnv(`SIGNAL_${signal}_ENDPOINT`);", "family SIGNAL_*_ENDPOINT"},
		{"const g = process.env[`TEMPLATE_${key.toUpperCase()}`];", "family TEMPLATE_*"},
		{`const KEY_CONST = "FROM_CONST"; process.env[KEY_CONST];`, "name FROM_CONST"},
		{`const ids = { flag: "FROM_PROP" }; process.env[ids.flag];`, "name FROM_PROP"},
		{`const h = process.env[someName2];`, "dynamic someName"},
		{`const i = getEnv("npm_config_" + proto + "_proxy");`, "family npm_config_*"},
		{`["CI_ONE", "CI_TWO"].some((sign) => sign in env)`, "name CI_TWO"},
		{`for (const key of Object.keys(process.env)) {}`, "dynamic Object.keys(process.env)"},
		{`isSectionEnabled("coreMandates");`, "name GEMINI_PROMPT_COREMANDATES"},
		{`const e = process.env;`, "dynamic = process.env ;"},
		{`const {env: e2} = process;`, "dynamic {env} = process"},
		{`x = {...process.env};`, "dynamic ... process.env }"},
		{`run(process.env);`, "dynamic ( process.env )"},
		{"const T = { k: \"A_NAME\", f: function () { this.k = q; } }; ((T.f)/**/)(); process.env[T.k];", "dynamic T.k"},
		{`const T = { k: "A_NAME" }[q]; x = process.env[T.k];`, "dynamic T.k"},
		{`let A_NAME; x = ({A_NAME} = process.env).SECRET_NAME;`, "dynamic {...} = process.env )"},
		{"const { SECRET_NAME, // the {\n B_NAME } = process.env;", "dynamic {...} = process.env ;"},
		{"f(\"\\\"typeof//\",\nprocess.env);", "dynamic , process.env )"},
		{`x = Reflect.get(process, k).SECRET_NAME;`, "dynamic process handed out"},
		{"const p = process\nconst x = p[k];", "dynamic p[...]"},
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
