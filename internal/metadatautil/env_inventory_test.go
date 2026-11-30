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
		{`const a = process.env.DIRECT_DOT;`, "name DIRECT_DOT"},
		{`const b = process2.env["DIRECT_BRACKET"];`, "name DIRECT_BRACKET"},
		{`if ("IN_CHECK" in process.env) {}`, "name IN_CHECK"},
		{`if (Object.hasOwn(process.env, "HAS_OWN")) {}`, "name HAS_OWN"},
		{`const { DESTRUCTURED, OTHER: renamed } = process.env;`, "name DESTRUCTURED"},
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
		{`x = globalThis.process.env;`, "dynamic = globalThis.process.env ;"},
		{`const e = process.env;`, "dynamic = process.env ;"},
		{`const {env: e2} = process;`, "dynamic {env} = process"},
		{`const { argv, env } = process3;`, "dynamic {env} = process"},
		{`x = process["env"];`, `dynamic = process["env"] ;`},
		{`x = process?.["env"].BRACKETED_ENV;`, "name BRACKETED_ENV"},
		{`Reflect.get(process.env, key);`, "dynamic ( process.env ,"},
		{`Reflect.get(process.env, "REFLECTED");`, "name REFLECTED"},
		{`Object.getOwnPropertyNames(process.env);`, "dynamic Object.getOwnPropertyNames(process.env)"},
		{`Object.entries(process.env);`, "dynamic Object.entries(process.env)"},
		{`x = {...process.env};`, "dynamic ... process.env }"},
		{`Object.assign({}, process.env);`, "dynamic , process.env )"},
		{`run(process.env);`, "dynamic ( process.env )"},
		{`x = process /* a */ . /* b */ env // c` + "\n" + `  .COMMENTED;`, "name COMMENTED"},
		{`x = process.env /* a */ ;`, "dynamic = process.env ;"},
		{`x = process.env[` + strings.Repeat("k", 130) + `];`, "dynamic process.env[...]"},
		{`x = process.env[key`, "dynamic process.env[...]"},
		{`x = node_process.env.NODE_PROCESS_NAME;`, "name NODE_PROCESS_NAME"},
		{`x = PROCESS.env?.UPPER_PROCESS_NAME;`, "name UPPER_PROCESS_NAME"},
		{`x = node_process.env;`, "dynamic = node_process.env ;"},
		{`x = PROCESS.env.MixedCase;`, "name MixedCase"},
		{`x = process.env?.OPTIONAL_NAME;`, "name OPTIONAL_NAME"},
		{`x = process?.env?.["OPTIONAL_BRACKET"];`, "name OPTIONAL_BRACKET"},
		{`x = process.env?.[key2];`, "dynamic key"},
		{`const { KEPT, ...rest } = process.env;`, "dynamic {...} = process.env"},
		{`x = process.env[UNASSIGNED_KEY];`, "dynamic UNASSIGNED_KEY"},
		{`const LOWER_KEY = "lowercase"; x = process.env[LOWER_KEY];`, "dynamic LOWER_KEY"},
		{`if ("PACKED"in process.env) {}`, "name PACKED"},
		{`x = process.env ?? {};`, "dynamic = process.env ?"},
		// The backstop: an env property, key, destructuring or import that no
		// rule reads, whatever the object, and a computed key on process.
		{`x = require("process").env;`, "dynamic ).env"},
		{`x = (0, process).env;`, "dynamic ).env"},
		{`x = globalThis["process"].env;`, "dynamic ].env"},
		{"x = process[`env`];", `dynamic = process["env"] ;`},
		{`x = process["e" + "nv"];`, "dynamic process[...]"},
		{`x = PROCESS?.[key];`, "dynamic PROCESS[...]"},
		{`import {env as E} from "process";`, "dynamic import {env} from process"},
		{`import q from "node:process"; x = q.env;`, "dynamic q.env"},
		{`x = options.env.lowercase;`, "dynamic options.env"},
		{`const { env } = other;`, "dynamic {env} = other"},
		{`x = process.\u{65}nv;`, "dynamic = process.env ;"},
		{`x = process.\u0065nv.ESCAPED_NAME;`, "name ESCAPED_NAME"},
		{`x = process_1.env;`, "dynamic = process_.env ;"},
		{`x = process.\u{0000065}nv.LONG_ESCAPE;`, "name LONG_ESCAPE"},
		// Round 6: escapes, regular expressions and templates near a binding, member calls,
		// long comments, unclosed strings, and a helper call inside a string.
		{`const KEY = "K_NAME"; function f(KEY, q = "\"") { g(";"); return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; [KEY, y = "\";"] = arr; process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; for (const [KEY, s = "\";"] of xs) process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; ({ KEY, s = "\"}" } = o); process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /;/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /\)/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /[)]/) { return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; function f(KEY, r = /"/) { g("x;"); return process.env[KEY]; }`, "dynamic KEY"},
		{`const KEY = "K_NAME"; f = (KEY, r = /;/) => process.env[KEY];`, "dynamic KEY"},
		{`const KEY = "K_NAME"; [KEY, q = a\u0028;] = arr; process.env[KEY];`, "dynamic KEY"},
		{"const KEY = \"K_NAME\"; function f(KEY, q = `${\"`\"}`) { g(\";\"); return process.env[KEY]; }", "dynamic KEY"},
		{`const T = { k: "A_NAME", f: function () { this.k = q; } }; T.f(); process.env[T.k];`, "dynamic T.k"},
		{`const T = { k: "A_NAME", f: function () { return this; } }; T.f().k = q; process.env[T.k];`, "dynamic T.k"},
		{`function g() { this.k = q; } const T = { k: "A_NAME", f: g }; T.f?.(); process.env[T.k];`, "dynamic T.k"},
		{"const T = { k: \"A_NAME\", f: g }; T.f``; process.env[T.k];", "dynamic T.k"},
		{`x = process./*` + strings.Repeat("c", 1100) + `*/env;`, "dynamic */ env"},
		{`x = process/*` + strings.Repeat("c", 1100) + `*/?.env;`, "dynamic */ env"},
		{"x = getEnv(\"a fooEnv('B_NAME') b\");", "!name B_NAME"},
		{`const KEY = "K_NAME"; [KEY, s = "` + strings.Repeat("s", 300) + `"] = q; process.env[KEY];`, "dynamic KEY"},
		{`x = process.env[T.k]; const T = { k: "A_NAME", s: "x }`, "dynamic T.k"},
	} {
		var got []string
		for _, entry := range ParseBundleEnv(tc.src) {
			got = append(got, entry.Kind+" "+entry.Key)
		}
		if absent, ok := strings.CutPrefix(tc.want, "!"); ok == slices.Contains(got, absent) {
			t.Errorf("ParseBundleEnv(%q) = %q, want %q", tc.src, got, tc.want)
		}
	}
	for _, src := range []string{`if (typeof process.env === "object") {}`, `x = "put it in your .env file";`, `x = obj.env2;`, `x = process["argv"];`, `const d = env.notAnEnvName;`, `const j = processEnv.ProcessEnvName;`, "typeof // c\n process.env;"} {
		if got := ParseBundleEnv(src); len(got) != 0 {
			t.Errorf("ParseBundleEnv(%q) = %v, want no entries", src, got)
		}
	}
	// Each use counts, so a new use behind a dynamic key changes its entry.
	var counts []string
	for _, entry := range ParseBundleEnv(strings.Repeat(`a = process.env; const {env: c} = process; process[k]; for (k in process.env); Object.keys(process.env); process.env[x.y]; getEnv(`+"`${k}`"+`); p = process; p[k]; process.env.has(n); `, 2)) {
		counts = append(counts, fmt.Sprint(entry.Key, " ", entry.Count))
	}
	if want := "= process.env ; 2,Object.keys(process.env) 2,getEnv(`${k}`) 2,in process.env 2,p[...] 2,process.env.has 2,process[...] 2,x.y 2,{env} = process 2"; strings.Join(counts, ",") != want {
		t.Errorf("ParseBundleEnv() counts = %q, want %q", counts, want)
	}
}
