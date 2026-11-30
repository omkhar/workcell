// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"os"
	"path/filepath"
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
		// Round 3: a key that is only part of an operand, a value that is not
		// a literal, and quoted, nested or method forms name nothing.
		{`Object.hasOwn(process.env, "GEMINI_" + name);`, "dynamic ( process.env ,"},
		{`Reflect.get(process.env, "PREFIX_" + n);`, "!name PREFIX_"},
		{`if (prefix + "_TOKEN" in process.env) {}`, "dynamic in process.env"},
		{`if (cfg["LIST"].some((n) => n in process.env)) {}`, "!name LIST"},
		{`let envVar = "https_proxy"; x = process.env[setting.envVar];`, "dynamic setting.envVar"},
		{`let tag = {envVar: "HTTPS_PROXY"}; x = process.env[tag.envVar];`, "dynamic tag.envVar"},
		{`const KEY = "A_NAME"; KEY = userInput; x = process.env[KEY];`, "dynamic KEY"},
		{`const T = {k: "B_NAME"}; T.k += s; x = env[T.k];`, "!name B_NAME"},
		{`const {"env": e} = process;`, "dynamic {env} = process"},
		{`const {["env"]: e} = process;`, "dynamic {env} = process"},
		{`x = Reflect.get(process, "env");`, `dynamic process, "env"`},
		{`x = Object.getOwnPropertyDescriptor(process, "env");`, `dynamic process, "env"`},
		{`import {"env" as e} from "process";`, "dynamic import {env} from process"},
		{`const {env = {}} = process;`, "dynamic {env} = process"},
		{`const {env: e = {}} = process;`, "dynamic {env} = process"},
		{`const {process: {env}} = globalThis;`, "dynamic {env} = globalThis"},
		{`const f = ({env}) => env;`, "dynamic {env} parameter"},
		{`x = process.env.hasOwnProperty(name);`, "dynamic process.env.hasOwnProperty"},
		{`x = process.env.hasOwnProperty.call(process.env, n);`, "!name hasOwnProperty"},
		{`x = process.env.lookup(name);`, "dynamic process.env.lookup"},
		{`const b = {x: "D_NAME"}; const a = {b: "F_NAME"}; process.env[a.b]; process.env[b.x];`, "name F_NAME"},
		{`if (cfg?.["LIST"].some((n) => n in process.env)) {}`, "!name LIST"},
		{`x = (0, process)[k];`, "dynamic process[...]"},
		{`const T = {k: "B_NAME"}; const k = s; x = env[T.k];`, "name B_NAME"},
		{`const R = {k: s}; const T = {k: "C_NAME"}; x = env[T.k];`, "!name C_NAME"},
		{"x = process.env[`${k}`];", "dynamic `${k}`"},
		{"x = getEnv(`${k}`);", "dynamic getEnv(`${k}`)"},
		{`x = require("process")[k];`, "dynamic process[...]"},
		{`x = globalThis["process"]["e" + "nv"];`, "dynamic process[...]"},
		{`const p = process; x = p["e" + "nv"];`, "dynamic p[...]"},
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
	for _, entry := range ParseBundleEnv(strings.Repeat(`a = process.env; const {env: c} = process; process[k]; for (k in process.env); Object.keys(process.env); process.env[x.y]; getEnv(`+"`${k}`"+`); `, 2)) {
		counts = append(counts, fmt.Sprint(entry.Key, " ", entry.Count))
	}
	if want := "= process.env ; 2,Object.keys(process.env) 2,getEnv(`${k}`) 2,in process.env 2,process[...] 2,x.y 2,{env} = process 2"; strings.Join(counts, ",") != want {
		t.Errorf("ParseBundleEnv() counts = %q, want %q", counts, want)
	}
}

// TestReadBundleEnvFixture reads a small bundle shaped like Gemini's, with
// the forms that the real bundle reads LOG_STREAM, LOG_TOKENS and
// __MINIMATCH_TESTING_PLATFORM__ through.
func TestReadBundleEnvFixture(t *testing.T) {
	t.Parallel()

	dir := filepath.Join("..", "..", "tests", "fixtures", "env", "bundle")
	entries, err := ReadBundleEnv(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Kind+" "+entry.Key)
	}
	want := []string{
		"name GEMINI_SANDBOX", "name GEMINI_WORKER_DEBUG", "name HTTPS_PROXY", "name LOG_STREAM",
		"name LOG_TOKENS", "name LRU_CACHE_IGNORE_AC_WARNING", "name NO_PROXY", "name SEATBELT_PROFILE",
		"name __MINIMATCH_TESTING_PLATFORM__", "name https_proxy",
		"family OTEL_EXPORTER_OTLP_*_HEADERS",
		"dynamic ... process.env ,", "dynamic = process.env ;", "dynamic Object.keys(process.env)", "dynamic {env} = process",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ReadBundleEnv() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The bundle is 3 JavaScript files of under 2 KiB.
	if _, err := readBundleEnv(dir, 2048, 2); err == nil || !strings.Contains(err.Error(), "more than 2") {
		t.Fatalf("readBundleEnv() past the file limit = %v, want an error", err)
	}
	if _, err := readBundleEnv(dir, 512, 3); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Fatalf("readBundleEnv() past the byte limit = %v, want an error", err)
	}
}

// TestParseBundleEnvWorkGrowsLinearly counts the bytes the parser reads, so
// that a key resolved through an assignment does not rescan the bundle.
func TestParseBundleEnvWorkGrowsLinearly(t *testing.T) {
	t.Parallel()

	work := func(n int) int {
		var src strings.Builder
		for i := range n {
			fmt.Fprintf(&src, "const KEY_%d = \"NAME_%d\"; process.env[KEY_%d]; var pad%d = 1;\n", i, i, i, i)
		}
		entries, read := parseBundleEnv(src.String())
		for _, want := range []string{"NAME_0", fmt.Sprintf("NAME_%d", n-1)} {
			if !slices.Contains(entries, EnvInventoryEntry{Kind: "name", Key: want, Class: envClassUnclassified}) {
				t.Fatalf("parseBundleEnv() with %d keys misses %s", n, want)
			}
		}
		return read
	}
	small, large := work(200), work(2000)
	if large > 12*small {
		t.Fatalf("parseBundleEnv() read %d bytes for 200 keys and %d for 2000, want linear growth", small, large)
	}
}

// TestReadBundleEnvRefusesSymlinks fails on any symlink in the bundle, and
// keeps each file's text from reaching into the next.
func TestReadBundleEnvRefusesSymlinks(t *testing.T) {
	t.Parallel()

	bundle := t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), `x = "SPLIT_NAME"`)
	mustWriteText(t, filepath.Join(bundle, "b.js"), `in process.env;`)
	if entries, err := ReadBundleEnv(bundle); err != nil || slices.ContainsFunc(entries, func(e EnvInventoryEntry) bool { return e.Key == "SPLIT_NAME" }) {
		t.Fatalf("ReadBundleEnv() = %v, %v; want no name across files", entries, err)
	}
	for _, link := range []string{"link.js", "link.txt", "dir"} {
		if err := os.Symlink(bundle, filepath.Join(bundle, link)); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadBundleEnv(bundle); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("ReadBundleEnv() with %s = %v, want a symlink error", link, err)
		}
		os.Remove(filepath.Join(bundle, link))
	}
}
