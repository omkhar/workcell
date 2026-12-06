// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const envInventoryWrapper = `#!/bin/bash
readonly PATH='/usr/bin:/bin'
export PATH

pin_runtime_env() {
  HOME=/state/agent-home
  export HOME
}

sanitize_gemini_sandbox_env() {
  export PINNED_ONE=""
  # New Gemini env names: env-inventory reconcile pins each one below.
  for env_name in \
    LOOP_LOGS_ENDPOINT LOOP_TRACES_ENDPOINT \
    LOOP_LOGS_HEADERS LOOP_TRACES_HEADERS; do
    export "${env_name}="
  done
}

pin_runtime_env
case "$1" in
  gemini)
    sanitize_gemini_sandbox_env
    SET_ONE=1 exec /usr/bin/node gemini.js
    ;;
esac
`

const envInventoryFixture = `# gemini-version: 1.2.3
reason	ui	Changes only how Gemini draws its UI.
name	HOME	set
name	LOOP_LOGS_ENDPOINT	pinned
name	LOOP_TRACES_HEADERS	pinned
name	PINNED_ONE	pinned
name	SET_ONE	set
name	TERM	ui
family	LOOP_*_ENDPOINT	pinned	0123456789ab
family	LOOP_*_HEADERS	pinned	0123456789ab
dynamic	key	ui	1	0123456789ab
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
	for _, line := range []string{"# gemini-version: 1.2.3\n", "reason\tui\t", "name\tHOME\tset\n", "name\tNEW_ONE\tunclassified\n", "name\tPINNED_ONE\tpinned\n", "name\tTERM\tui\n", "dynamic\tkey\tunclassified\t2\t", "name\tNODE_TLS_REJECT_UNAUTHORIZED\tunclassified\n", "name\tTZ\tunclassified\n"} {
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

	// A symlinked fixture folder cannot redirect the write.
	outside, dir := t.TempDir(), filepath.Dir(EnvFixturePath(root))
	if err := os.RemoveAll(dir); err != nil || os.Symlink(outside, dir) != nil {
		t.Fatal("cannot replace the fixture folder with a symlink")
	}
	if err := WriteEnvInventory(root, bundle); err == nil {
		t.Fatal("WriteEnvInventory() through a symlinked folder = nil, want an error")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote %v outside the checkout", entries)
	}
}

// classifyEnvFixture gives class to each unclassified entry of the fixture.
func classifyEnvFixture(t *testing.T, root, class string) {
	t.Helper()
	inv, err := ReadEnvInventory(root)
	if err != nil {
		t.Fatal(err)
	}
	for i := range inv.Entries {
		if inv.Entries[i].Class == envClassUnclassified {
			inv.Entries[i].Class = class
		}
	}
	mustWriteText(t, EnvFixturePath(root), string(RenderEnvInventory(inv)))
}

// A family or dynamic entry keeps its class across a Gemini bump only while
// its count and context fingerprint stay the same. A new read through the
// same alias, at the same count, resets it. A name keeps its class, and a new
// name read through an alias far from it is a new, unclassified entry.
func TestEnvInventoryWriteKeepsClassesByContext(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, envInventoryFixture)
	bundle := filepath.Join(root, "bundle")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	family := "process.env[`LOOP_${x}_ENDPOINT`];\n"
	mustWriteText(t, filepath.Join(bundle, "a.js"), family+"e = process.env; leak(e.HOME);")
	if err := WriteEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	}
	classifyEnvFixture(t, root, "ui")
	mustWriteText(t, filepath.Join(root, "runtime", "container", "providers", "package.json"), `{"dependencies": {"@google/gemini-cli": "1.3.0"}}`)
	for name, c := range map[string]struct {
		code, copy, want, fresh string
	}{
		// A new copy of a chunk, as the bundle repeats them, keeps both.
		"chunk copy": {family + "e = process.env; leak(e.HOME);", family + "e2 = process.env; leak(e2.HOME);", "ui", ""},
		"new read":   {family + "e = process.env; leak(e.ANYTHING_NEW);", "", "unclassified", "ANYTHING_NEW"},
		"second use": {family + "e = process.env; leak(e.HOME); f = process.env; leak(f.HOME);", "", "unclassified", ""},
		"far read":   {family + "e = process.env; leak(e.HOME);\n" + strings.Repeat("work();\n", 40) + "leak(e.FAR_NEW);", "", "unclassified", "FAR_NEW"},
	} {
		mustWriteText(t, filepath.Join(bundle, "a.js"), c.code)
		mustWriteText(t, filepath.Join(bundle, "b.js"), c.copy)
		inv, _, err := renderEnvInventory(root, bundle)
		if err != nil {
			t.Fatal(err)
		}
		fresh := c.fresh == ""
		for _, entry := range inv.Entries {
			want := map[string]string{"family": "ui", "dynamic": c.want}[entry.Kind]
			if entry.Kind == "name" && entry.Key == c.fresh {
				want, fresh = "unclassified", true
			} else if entry.Kind == "name" && entry.Class == envClassUnclassified {
				want = "a class"
			}
			if want != "" && entry.Class != want {
				t.Errorf("%s: %s %s is %s, want %s", name, entry.Kind, entry.Key, entry.Class, want)
			}
		}
		if !fresh {
			t.Errorf("%s: the write missed name %s", name, c.fresh)
		}
		// A reason stays while an entry waits for a review.
		if _, ok := inv.Reasons["ui"]; !ok {
			t.Errorf("%s: the write dropped reason ui", name)
		}
	}
}

// The reconcile denies each new name with an unset pin, classes the names
// that the wrapper already pins or sets and the standard names, and holds
// the rest for a review.
func TestReconcileEnvInventory(t *testing.T) {
	t.Parallel()

	reasons := ""
	for _, id := range []string{"agent-reach", "debug", "node-start", "runtime", "spare", "terminal"} {
		reasons += "reason\t" + id + "\tA reason.\n"
	}
	// SET_ONE and LOOP_LOGS_HEADERS are new to the fixture, and the wrapper
	// sets or pins each. An entrypoint names MENTIONED_ONE and NODE_OPTIONS.
	root := writeEnvCheckRepo(t, strings.Replace(envInventoryFixture, "name\tSET_ONE\tset\n", "", 1)+reasons)
	mustWriteText(t, filepath.Join(root, "runtime", "container", "entrypoint.sh"), "export MENTIONED_ONE NODE_OPTIONS=--no-global-search-paths\n")
	bundle, wrapperPath := t.TempDir(), filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM; process.env.NEW_ONE; process.env.new_two; process.env.PINNED_ONE; process.env.SET_ONE; process.env.LOOP_LOGS_HEADERS; process.env._; process.env.LANG; process.env.PAGER; process.env["A-B"]; process.env[key]; process.env.MENTIONED_ONE; process.env.LD_PRELOAD; process.env.BASH_ENV; process.env.UID;`)
	pinned, err := ReconcileEnvInventory(root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"GOOGLE_API_CERTIFICATE_CONFIG", "NEW_ONE", "NODE_TLS_REJECT_UNAUTHORIZED", "new_two"}; !slices.Equal(slices.Sorted(slices.Values(pinned)), want) {
		t.Errorf("pinned = %q, want %q", pinned, want)
	}
	wrapper, _ := os.ReadFile(wrapperPath)
	for _, want := range []string{envWrapperMarker + "\n  unset -v GOOGLE_API_CERTIFICATE_CONFIG\n", "\n  unset -v NEW_ONE\n", "\n  unset -v new_two\n  for env_name", "-UV_THREADPOOL_SIZE", "-unset -v _\n", "-MENTIONED_ONE", "-unset -v NODE_OPTIONS", "-LD_PRELOAD", "-BASH_ENV", "-UID", "-A-B"} {
		if strings.HasPrefix(want, "-") == strings.Contains(string(wrapper), strings.TrimPrefix(want, "-")) {
			t.Errorf("wrapper lacks %q, or holds the name after a -:\n%s", want, wrapper)
		}
	}
	if info, err := os.Stat(wrapperPath); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("wrapper mode = %v (%v), want it kept", info.Mode(), err)
	}
	fixture, _ := os.ReadFile(EnvFixturePath(root))
	for _, line := range []string{"name\tTERM\tui\n", "name\tNEW_ONE\tpinned\n", "name\tnew_two\tpinned\n", "name\tPINNED_ONE\tpinned\n", "name\tSET_ONE\tset\n", "name\tLOOP_LOGS_HEADERS\tpinned\n", "name\t_\truntime\n", "name\tLANG\tterminal\n", "name\tPAGER\tagent-reach\n", "name\tUV_THREADPOOL_SIZE\truntime\n", "name\tA-B\tstart-env\n", "name\tTMPDIR\tstart-env\n", "name\tMENTIONED_ONE\tstart-env\n", "name\tNODE_OPTIONS\tstart-env\n", "name\tLD_PRELOAD\tstart-env\n", "name\tBASH_ENV\tstart-env\n", "name\tUID\tstart-env\n", "\ndynamic\tkey\trecorded\t", "\nreason\trecorded\t" + EnvRecordedReason + "\n", "\nreason\tstart-env\t" + EnvStartEnvReason + "\n", "-\tunclassified", "-\nreason\tspare\t"} {
		if strings.HasPrefix(line, "-") == strings.Contains(string(fixture), strings.TrimPrefix(line, "-")) {
			t.Errorf("fixture lacks %q, or holds it after a -:\n%s", line, fixture)
		}
	}
	// No entry waits for a review, so the check passes.
	if err := CheckEnvInventory(root); err != nil {
		t.Errorf("CheckEnvInventory() = %v, want nil", err)
	}
	// A second reconcile changes nothing.
	if again, err := ReconcileEnvInventory(root, bundle); err != nil || len(again) > 0 {
		t.Fatalf("second ReconcileEnvInventory() = %q, %v", again, err)
	} else if got, _ := os.ReadFile(wrapperPath); string(got) != string(wrapper) {
		t.Errorf("a second reconcile changed the wrapper:\n%s", got)
	} else if got, _ := os.ReadFile(EnvFixturePath(root)); string(got) != string(fixture) {
		t.Errorf("a second reconcile changed the fixture:\n%s", got)
	}
	// Once no Workcell source names MENTIONED_ONE, the reconcile pins it,
	// and the check fails until it does.
	mustWriteText(t, filepath.Join(root, "runtime", "container", "entrypoint.sh"), "export NODE_OPTIONS=--no-global-search-paths\n")
	if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "name MENTIONED_ONE is start-env, but the wrapper can unset it") {
		t.Errorf("CheckEnvInventory() = %v, want the start-env name that the wrapper can unset", err)
	}
	if again, err := ReconcileEnvInventory(root, bundle); err != nil || !slices.Equal(again, []string{"MENTIONED_ONE"}) {
		t.Errorf("ReconcileEnvInventory() = %q, %v, want MENTIONED_ONE pinned", again, err)
	} else if err := CheckEnvInventory(root); err != nil {
		t.Errorf("CheckEnvInventory() = %v, want nil", err)
	}
	// A pin under the marker of a name that a Workcell source names, that
	// bash owns or that the wrapper sets fails the check.
	for _, name := range []string{"NODE_OPTIONS", "BASH_ENV", "SET_ONE"} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "entrypoint.sh"), "export NODE_OPTIONS=--no-global-search-paths\n")
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", envWrapperMarker+"\n  unset -v "+name+"\n", 1))
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "unsets "+name+" under its marker") {
			t.Errorf("CheckEnvInventory() with a pin of %s = %v, want a marker problem", name, err)
		}
	}
	// A file that the parser refuses stops the reconcile.
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.NEWER; (")
	if _, err := ReconcileEnvInventory(root, bundle); err == nil || !strings.Contains(err.Error(), "cannot parse") {
		t.Errorf("ReconcileEnvInventory() of a bundle that does not parse = %v, want an error", err)
	}
	// Without exactly one marker in sanitize_gemini_sandbox_env, or with a
	// fixture that does not parse or is missing, nothing is pinned.
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.NEWER;`)
	noMarker := strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", "", 1)
	for name, c := range map[string][2]string{
		"stale fixture":  {"# gemini-version: 1.2.3\nname\tTERM\n", envInventoryWrapper},
		"no fixture":     {"", envInventoryWrapper},
		"no marker":      {envInventoryFixture, noMarker},
		"two markers":    {envInventoryFixture, strings.Replace(envInventoryWrapper, envWrapperMarker, envWrapperMarker+"\n"+envWrapperMarker, 1)},
		"outside":        {envInventoryFixture, strings.Replace(noMarker, "pin_runtime_env() {\n", "pin_runtime_env() {\n"+envWrapperMarker+"\n", 1)},
		"no sanitize fn": {envInventoryFixture, strings.Replace(envInventoryWrapper, "sanitize_gemini_sandbox_env() {", "other() {", 1)},
	} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		wrapper := filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
		mustWriteText(t, wrapper, c[1])
		if c[0] == "" {
			os.Remove(EnvFixturePath(root))
		} else {
			mustWriteText(t, EnvFixturePath(root), c[0])
		}
		if _, err := ReconcileEnvInventory(root, bundle); err == nil {
			t.Errorf("%s: ReconcileEnvInventory() = nil, want an error", name)
		} else if got, _ := os.ReadFile(wrapper); string(got) != c[1] {
			t.Errorf("%s: a failed reconcile changed the wrapper:\n%s", name, got)
		}
	}
}

func TestReconcileEnvInventoryKeepsPinnedFamilies(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ fixture, wrapper, want string }{
		"pinned":     {envInventoryFixture, envInventoryWrapper, "family\tLOOP_*_ENDPOINT\tpinned\t"},
		"unpinned":   {envInventoryFixture, strings.Replace(envInventoryWrapper, "LOOP_LOGS_ENDPOINT LOOP_TRACES_ENDPOINT", "OTHER", 1), "family\tLOOP_*_ENDPOINT\trecorded\t"},
		"not pinned": {strings.Replace(envInventoryFixture, "family\tLOOP_*_ENDPOINT\tpinned", "family\tLOOP_*_ENDPOINT\tui", 1), envInventoryWrapper, "family\tLOOP_*_ENDPOINT\trecorded\t"},
		"recorded":   {strings.Replace(envInventoryFixture, "family\tLOOP_*_ENDPOINT\tpinned", "family\tLOOP_*_ENDPOINT\trecorded", 1), envInventoryWrapper, "family\tLOOP_*_ENDPOINT\trecorded\t"},
	} {
		root, bundle := writeEnvCheckRepo(t, c.fixture), t.TempDir()
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), c.wrapper)
		mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM; process.env.PINNED_ONE; process.env.LOOP_LOGS_ENDPOINT; process.env.LOOP_TRACES_HEADERS; process.env.SET_ONE; process.env[key];\nconst e = readFileFromEnv(`LOOP_${s}_ENDPOINT`);\nconst h = readFileFromEnv(`LOOP_${s}_HEADERS`);")
		if _, err := ReconcileEnvInventory(root, bundle); err != nil {
			t.Fatal(err)
		}
		fixture, _ := os.ReadFile(EnvFixturePath(root))
		if !strings.Contains(string(fixture), c.want) || strings.Contains(string(fixture), "0123456789ab\nfamily") {
			t.Errorf("%s: fixture lacks %q at a new fingerprint:\n%s", name, c.want, fixture)
		}
		// Without its wrapper pins, only the name that the fixture still
		// lists as pinned fails the check.
		if err := CheckEnvInventory(root); (err != nil) != (name == "unpinned") || err != nil && strings.Contains(err.Error(), "family") {
			t.Errorf("%s: CheckEnvInventory() = %v", name, err)
		}
	}
}

// writeEnvCheckRepo adds the provider wrapper to an inventory repository.
func writeEnvCheckRepo(t *testing.T, fixture string) string {
	t.Helper()
	root := writeEnvInventoryRepo(t, fixture)
	mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), envInventoryWrapper)
	return root
}

func TestCheckEnvInventory(t *testing.T) {
	t.Parallel()

	if err := CheckEnvInventory(writeEnvCheckRepo(t, envInventoryFixture)); err != nil {
		t.Fatalf("CheckEnvInventory() = %v, want nil", err)
	}
	cases := map[string]struct{ old, new, want string }{
		"unclassified":         {"name\tTERM\tui", "name\tTERM\tunclassified", "name TERM is not classified"},
		"unknown reason":       {"name\tTERM\tui", "name\tTERM\tnope", "name TERM is not classified"},
		"unused reason":        {"reason\tui\t", "reason\tspare\tSpare.\nreason\tui\t", "reason spare is unused"},
		"pinned not pinned":    {"name\tTERM\tui", "name\tTERM\tpinned", "TERM is pinned, but sanitize_gemini_sandbox_env"},
		"set not set":          {"name\tTERM\tui", "name\tTERM\tset", "TERM is set, but the Gemini exec"},
		"pin passed":           {"name\tPINNED_ONE\tpinned", "name\tPINNED_ONE\tui", "the provider wrapper pins or sets PINNED_ONE"},
		"always set passed":    {"name\tHOME\tset", "name\tHOME\tui", "the provider wrapper pins or sets HOME"},
		"dynamic pinned":       {"dynamic\tkey\tui", "dynamic\tkey\tpinned", "dynamic key cannot be pinned"},
		"stale stamp":          {"1.2.3", "1.2.2", "stamp 1.2.2 does not match the gemini pin 1.2.3"},
		"family name passed":   {"name\tLOOP_TRACES_HEADERS\tpinned", "name\tLOOP_TRACES_HEADERS\tui", "its name LOOP_TRACES_HEADERS is ui"},
		"dynamic unclassified": {"dynamic\tkey\tui", "dynamic\tkey\tunclassified", "dynamic key is not classified"},
		"family unclassified":  {"family\tLOOP_*_ENDPOINT\tpinned", "family\tLOOP_*_ENDPOINT\tunclassified", "family LOOP_*_ENDPOINT is not classified"},
		"family set":           {"family\tLOOP_*_ENDPOINT\tpinned", "family\tLOOP_*_ENDPOINT\tset", "family LOOP_*_ENDPOINT cannot be set"},
		"dynamic unknown":      {"dynamic\tkey\tui", "dynamic\tkey\tnope", "dynamic key is not classified"},
	}
	for name, c := range cases {
		root := writeEnvCheckRepo(t, strings.Replace(envInventoryFixture, c.old, c.new, 1))
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: CheckEnvInventory() = %v, want %q", name, err, c.want)
		}
	}
	// A pinned family needs the wrapper to pin each shared signal. LOGS and
	// TRACES expand both families, so dropping one expansion fails.
	root := writeEnvCheckRepo(t, envInventoryFixture)
	mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, "LOOP_TRACES_HEADERS;", "OTHER;", 1))
	if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "does not pin LOOP_TRACES_HEADERS") {
		t.Errorf("CheckEnvInventory() = %v, want the missing LOOP_TRACES_HEADERS pin", err)
	}
	// A pin counts only as a command the function always runs.
	for name, decoy := range map[string]string{
		"comment":   "  # export PINNED_ONE=\"\"\n",
		"condition": "  if false; then\n    export PINNED_ONE=\"\"\n  fi\n",
		"heredoc":   "  cat <<'EOF'\nexport PINNED_ONE=\"\"\nEOF\n",
		"no value":  "  export PINNED_ONE\n",
	} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		wrapper := strings.Replace(envInventoryWrapper, "  export PINNED_ONE=\"\"\n", decoy, 1)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), wrapper)
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "PINNED_ONE is pinned, but") {
			t.Errorf("%s: CheckEnvInventory() = %v, want PINNED_ONE unpinned", name, err)
		}
	}
	for name, fixture := range map[string]string{
		"no stamp":    strings.Replace(envInventoryFixture, "# gemini-version: 1.2.3\n", "", 1),
		"two stamps":  "# gemini-version: 1.2.3\n" + envInventoryFixture,
		"no count":    strings.Replace(envInventoryFixture, "\tui\t1\t", "\tui\t", 1),
		"zero count":  strings.Replace(envInventoryFixture, "\tui\t1\t", "\tui\t0\t", 1),
		"no context":  strings.Replace(envInventoryFixture, "\tui\t1\t0123456789ab", "\tui\t1", 1),
		"bad context": strings.Replace(envInventoryFixture, "pinned\t0123456789ab", "pinned\t0123456789AB", 1),
		"bad kind":    envInventoryFixture + "flag\t--x\tui\n",
		"twice":       envInventoryFixture + "name\tTERM\tui\n",
		"spaces":      envInventoryFixture + "name TERM ui\n",
		"reserved":    envInventoryFixture + "reason\tpinned\tNo.\n",
	} {
		if err := CheckEnvInventory(writeEnvCheckRepo(t, fixture)); err == nil {
			t.Errorf("%s: CheckEnvInventory() = nil, want an error", name)
		}
	}
}

func TestCheckEnvInventoryFindsANewName(t *testing.T) {
	t.Parallel()

	root := writeEnvCheckRepo(t, envInventoryFixture)
	bundle := filepath.Join(root, "bundle")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM; process.env[key];")
	if err := WriteEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	}
	classifyEnvFixture(t, root, "ui")
	if err := CheckEnvInventory(root); err != nil {
		t.Fatal(err)
	}
	// A new name, and a second use behind the same dynamic key, fail
	// compare and, once written, the check.
	mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM; process.env.NEW_ONE; process.env[key]; process.env[key];")
	if err := CompareEnvInventory(root, bundle); err == nil {
		t.Fatal("CompareEnvInventory() = nil, want the new entries")
	}
	if err := WriteEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	}
	if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "dynamic key is not classified") || !strings.Contains(err.Error(), "name NEW_ONE is not classified") {
		t.Fatalf("CheckEnvInventory() = %v, want NEW_ONE and dynamic key unclassified", err)
	}
}

// A key with a tab, a line end or a backslash is written escaped, so that the
// fixture reads back the same. A fixture that does not parse warns, and a
// write goes on with every entry unclassified.
func TestEnvInventoryEscapesFields(t *testing.T) {
	t.Parallel()

	inv := EnvInventory{Version: "1.2.3", Reasons: map[string]string{"ui": "a\treason\\n\n"}}
	for _, key := range []string{"\\\t\\n\n", "a\nb\r", "a\tb", `a\\`, `a\tb`} {
		inv.Entries = append(inv.Entries, EnvInventoryEntry{Kind: "dynamic", Key: key, Class: "ui", Context: "0123456789ab", Count: 1})
	}
	slices.SortFunc(inv.Entries, compareEnvEntries)
	if got, err := ParseEnvInventory("fixture", RenderEnvInventory(inv)); err != nil || !reflect.DeepEqual(got, inv) {
		t.Fatalf("ParseEnvInventory(RenderEnvInventory(%v)) = %v, %v", inv, got, err)
	}
	root := writeEnvInventoryRepo(t, envInventoryFixture)
	bundle := filepath.Join(root, "bundle")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), "x = getEnv(`${a}\tB`);\ny = process.env[`${a}\nB`];\nz = process.env[`A\t${b}\\\\`];\nprintEnv(`${key}\t${value}`);\n")
	for _, fixture := range []string{"", "# gemini-version: 1.2.3\nname\tHOME\tset\nname\tA\n"} {
		if fixture != "" {
			mustWriteText(t, EnvFixturePath(root), fixture)
		}
		if err := WriteEnvInventory(root, bundle); err != nil {
			t.Fatalf("WriteEnvInventory() over %q = %v", fixture, err)
		}
		if err := CompareEnvInventory(root, bundle); err != nil {
			t.Fatalf("CompareEnvInventory() after a write over %q = %v", fixture, err)
		}
	}
	inv, err := ReadEnvInventory(root)
	if err != nil || !slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Key == "A\t*\\\\" }) {
		t.Fatalf("ReadEnvInventory() = %v, %v; want family A\\t*\\\\", inv, err)
	}
	if slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Class != envClassUnclassified }) {
		t.Errorf("a write over a fixture that does not parse kept a class: %v", inv.Entries)
	}
}

func TestRestampEnvInventory(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, envInventoryFixture)
	inv, _ := ReadEnvInventory(root)
	inv.Version = "1.3.0"
	mustWriteText(t, filepath.Join(root, "runtime", "container", "providers", "package.json"), `{"dependencies": {"@google/gemini-cli": "1.3.0"}}`)
	if err := RestampEnvInventory(root); err != nil {
		t.Fatal(err)
	}
	if restamped, _ := os.ReadFile(EnvFixturePath(root)); string(restamped) != string(RenderEnvInventory(inv)) {
		t.Fatalf("restamped fixture = %q, want %q", restamped, RenderEnvInventory(inv))
	}
}

// TestEnvInventoryRealRepo keeps the checked-in inventory classified, stamped
// with the Gemini pin and in step with the provider wrapper, so validate fails
// before container smoke.
func TestEnvInventoryRealRepo(t *testing.T) {
	t.Parallel()

	root := filepath.Join("..", "..")
	if err := CheckEnvInventory(root); err != nil {
		t.Fatal(err)
	}
	// Node reads these itself, so only the write adds them.
	inv, err := ReadEnvInventory(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range envRuntimeNames {
		if !slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Kind == "name" && e.Key == name }) {
			t.Errorf("the env fixture lacks the runtime name %s", name)
		}
	}
	// The reconcile needs its marker in sanitize_gemini_sandbox_env.
	if err := pinGeminiEnv(root, nil); err != nil {
		t.Fatal(err)
	}
}
