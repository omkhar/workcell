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
	} {
		var got []string
		for _, entry := range ParseBundleEnv(tc.src) {
			got = append(got, entry.Kind+" "+entry.Key)
		}
		if !slices.Contains(got, tc.want) {
			t.Errorf("ParseBundleEnv(%q) = %q, want it to hold %q", tc.src, got, tc.want)
		}
	}
	for _, src := range []string{`if (typeof process.env === "object") {}`, `x = "put it in your .env file";`, `x = obj.env2;`, `x = process["argv"];`, `const d = env.notAnEnvName;`, `const j = processEnv.ProcessEnvName;`} {
		if got := ParseBundleEnv(src); len(got) != 0 {
			t.Errorf("ParseBundleEnv(%q) = %v, want no entries", src, got)
		}
	}
	// Each use counts, so a new alias changes its entry.
	if got := ParseBundleEnv(`a = process.env; b = process.env;`); len(got) != 1 || got[0].Count != 2 {
		t.Errorf("ParseBundleEnv() of two aliases = %v, want one entry of count 2", got)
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

const envInventoryFixture = `# gemini-version: 1.2.3
reason	ui	Changes only how Gemini draws its UI.
name	HOME	set
name	LOOP_LOGS_ENDPOINT	pinned
name	LOOP_TRACES_HEADERS	pinned
name	PINNED_ONE	pinned
name	SET_ONE	set
name	TERM	ui
family	LOOP_*_ENDPOINT	pinned
family	LOOP_*_HEADERS	pinned
dynamic	key	ui	1
`

func writeEnvInventoryRepo(t *testing.T, fixture string) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"adapters/gemini", "runtime/container/providers", "tests/fixtures/env"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mustWriteText(t, filepath.Join(root, "adapters", "gemini", "adapter.toml"), "schema = 1\nid = \"gemini\"\ntier = \"certified\"\nbinary = \"gemini\"\n\n[install]\nmethod = \"npm\"\npackage = \"@google/gemini-cli\"\nprovenance = \"scripts/verify.sh\"\n")
	mustWriteText(t, filepath.Join(root, "runtime", "container", "providers", "package.json"), `{"dependencies": {"@google/gemini-cli": "1.2.3"}}`)
	if fixture != "" {
		mustWriteText(t, EnvFixturePath(root), fixture)
	}
	return root
}

func TestEnvInventoryWriteKeepsClasses(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, envInventoryFixture)
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(filepath.Join(bundle, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM; process.env.PINNED_ONE; process.env.NEW_ONE; process.env[key]; process.env[key];")
	mustWriteText(t, filepath.Join(bundle, "nested", "b.mjs"), "process.env.HOME;")
	mustWriteText(t, filepath.Join(bundle, "notes.txt"), "process.env.IGNORED;")
	if err := CompareEnvInventory(root, bundle); err == nil {
		t.Fatal("CompareEnvInventory() = nil, want a difference")
	}
	if err := WriteEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(EnvFixturePath(root))
	if err != nil {
		t.Fatal(err)
	}
	body := string(got)
	for _, line := range []string{"# gemini-version: 1.2.3\n", "reason\tui\t", "name\tHOME\tset\n", "name\tNEW_ONE\tunclassified\n", "name\tPINNED_ONE\tpinned\n", "name\tTERM\tui\n", "dynamic\tkey\tunclassified\t2\n"} {
		if !strings.Contains(body, line) {
			t.Errorf("written fixture lacks %q:\n%s", line, body)
		}
	}
	if strings.Contains(body, "IGNORED") || strings.Contains(body, "LOOP_") {
		t.Errorf("written fixture keeps an entry the bundle does not read:\n%s", body)
	}
	if err := CompareEnvInventory(root, bundle); err != nil {
		t.Fatalf("CompareEnvInventory() after write = %v", err)
	}

	// A symlink in the bundle fails the read instead of being skipped.
	if err := os.Symlink(filepath.Join(bundle, "a.js"), filepath.Join(bundle, "link.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundleEnv(bundle); err == nil {
		t.Fatal("ReadBundleEnv() with a symlink = nil, want an error")
	}
	// A symlinked fixture folder cannot redirect the write.
	outside, dir := t.TempDir(), filepath.Dir(EnvFixturePath(root))
	if err := os.RemoveAll(dir); err != nil || os.Symlink(outside, dir) != nil {
		t.Fatal("cannot replace the fixture folder with a symlink")
	}
	if err := os.Remove(filepath.Join(bundle, "link.js")); err != nil || WriteEnvInventory(root, bundle) == nil {
		t.Fatalf("WriteEnvInventory() through a symlinked folder = nil (%v), want an error", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote %v outside the checkout", entries)
	}
}
