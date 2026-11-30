// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseBundleEnv(t *testing.T) {
	t.Parallel()

	src := strings.Join([]string{
		`const a = process.env.DIRECT_DOT;`,
		`const b = process2.env["DIRECT_BRACKET"];`,
		`if ("IN_CHECK" in process.env) {}`,
		`if (Object.hasOwn(process.env, "HAS_OWN")) {}`,
		`const { DESTRUCTURED, OTHER: renamed } = process.env;`,
		`const c = env2.ALIAS_NAME;`,
		`const d = env.notAnEnvName;`,
		`const e = (0, core_1.getStringFromEnv)("HELPER_NAME");`,
		"const f = readFileFromEnv(`SIGNAL_${signal}_ENDPOINT`);",
		"const g = process.env[`TEMPLATE_${key.toUpperCase()}`];",
		`const KEY_CONST = "FROM_CONST"; process.env[KEY_CONST];`,
		`const ids = { flag: "FROM_PROP" }; process.env[ids.flag];`,
		`const h = process.env[someName2];`,
		`const i = getEnv("npm_config_" + proto + "_proxy");`,
		`["CI_ONE", "CI_TWO"].some((sign) => sign in env)`,
		`for (const key of Object.keys(process.env)) {}`,
		`isSectionEnabled("coreMandates");`,
		`const j = processEnv.ProcessEnvName;`,
	}, "\n")
	var got []string
	for _, entry := range ParseBundleEnv(src) {
		if entry.Class != envClassUnclassified {
			t.Errorf("%s %s has class %q, want unclassified", entry.Kind, entry.Key, entry.Class)
		}
		got = append(got, entry.Kind+" "+entry.Key)
	}
	want := []string{
		"name ALIAS_NAME", "name CI_ONE", "name CI_TWO", "name DESTRUCTURED", "name DIRECT_BRACKET",
		"name DIRECT_DOT", "name FROM_CONST", "name FROM_PROP", "name GEMINI_PROMPT_COREMANDATES",
		"name HAS_OWN", "name HELPER_NAME", "name IN_CHECK", "name OTHER",
		"family SIGNAL_*_ENDPOINT", "family TEMPLATE_*", "family npm_config_*",
		"dynamic Object.keys(process.env)", "dynamic someName",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ParseBundleEnv() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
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
dynamic	key	ui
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

func TestEnvInventoryWriteKeepsClassesAndRestamps(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, envInventoryFixture)
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(filepath.Join(bundle, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM; process.env.PINNED_ONE; process.env.NEW_ONE;")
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
	for _, line := range []string{"# gemini-version: 1.2.3\n", "reason\tui\t", "name\tHOME\tset\n", "name\tNEW_ONE\tunclassified\n", "name\tPINNED_ONE\tpinned\n", "name\tTERM\tui\n"} {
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

	mustWriteText(t, filepath.Join(root, "runtime", "container", "providers", "package.json"), `{"dependencies": {"@google/gemini-cli": "1.3.0"}}`)
	if err := RestampEnvInventory(root); err != nil {
		t.Fatal(err)
	}
	restamped, _ := os.ReadFile(EnvFixturePath(root))
	if want := strings.Replace(body, "1.2.3", "1.3.0", 1); string(restamped) != want {
		t.Fatalf("restamped fixture = %q, want %q", restamped, want)
	}

	// A symlink in the bundle fails the read instead of being skipped.
	if err := os.Symlink(filepath.Join(bundle, "a.js"), filepath.Join(bundle, "link.js")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundleEnv(bundle); err == nil {
		t.Fatal("ReadBundleEnv() with a symlink = nil, want an error")
	}
}

func TestWriteEnvInventoryRefusesSymlinkedParent(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, "")
	bundle := filepath.Join(root, "bundle")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM;")
	dir := filepath.Dir(EnvFixturePath(root))
	outside := t.TempDir()
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, dir); err != nil {
		t.Fatal(err)
	}
	if err := WriteEnvInventory(root, bundle); err == nil {
		t.Fatal("WriteEnvInventory() through a symlinked parent = nil, want error")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote %v outside the checkout", entries)
	}
}
