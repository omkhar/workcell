// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"os"
	"path/filepath"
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
// same alias, at the same count, resets it.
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
		code, copy, want string
	}{
		// A new copy of a chunk, as the bundle repeats them, keeps both.
		"chunk copy": {family + "e = process.env; leak(e.HOME);", family + "e2 = process.env; leak(e2.HOME);", "ui"},
		"new read":   {family + "e = process.env; leak(e.ANYTHING_NEW);", "", "unclassified"},
		"second use": {family + "e = process.env; leak(e.HOME); f = process.env; leak(f.HOME);", "", "unclassified"},
	} {
		mustWriteText(t, filepath.Join(bundle, "a.js"), c.code)
		mustWriteText(t, filepath.Join(bundle, "b.js"), c.copy)
		inv, err := renderEnvInventory(root, bundle)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range inv.Entries {
			want := map[string]string{"family": "ui", "dynamic": c.want}[entry.Kind]
			if want != "" && entry.Class != want {
				t.Errorf("%s: %s %s is %s, want %s", name, entry.Kind, entry.Key, entry.Class, want)
			}
		}
		// A reason stays while an entry waits for a review.
		if _, ok := inv.Reasons["ui"]; !ok {
			t.Errorf("%s: the write dropped reason ui", name)
		}
	}
}

// The reconcile denies each new name with an empty pin, classes the names
// that the wrapper already pins or sets and the standard names, and holds
// the rest for a review.
func TestReconcileEnvInventory(t *testing.T) {
	t.Parallel()

	reasons := ""
	for _, id := range []string{"agent-reach", "debug", "node-start", "runtime", "terminal"} {
		reasons += "reason\t" + id + "\tA reason.\n"
	}
	root := writeEnvCheckRepo(t, envInventoryFixture+reasons)
	bundle := filepath.Join(root, "bundle")
	if err := os.Mkdir(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM; process.env.NEW_ONE; process.env.new_two; process.env.PINNED_ONE; process.env.SET_ONE; process.env.LANG; process.env.PAGER; process.env["A-B"]; process.env[key];`)
	held, err := ReconcileEnvInventory(root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	// The test wrapper does not set TMPDIR, so it waits too.
	if want := []string{"name A-B", "name TMPDIR"}; !slices.Equal(held, want) {
		t.Errorf("held = %q, want %q", held, want)
	}
	wrapper, err := os.ReadFile(filepath.Join(root, "runtime", "container", "provider-wrapper.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{envWrapperMarker + "\n  export GOOGLE_API_CERTIFICATE_CONFIG=\"\"\n", "\n  export NEW_ONE=\"\"\n", "\n  export new_two=\"\"\n  for env_name"} {
		if !strings.Contains(string(wrapper), want) {
			t.Errorf("wrapper lacks %q:\n%s", want, wrapper)
		}
	}
	if strings.Contains(string(wrapper), "UV_THREADPOOL_SIZE") {
		t.Errorf("the reconcile pinned a standard name:\n%s", wrapper)
	}
	if info, err := os.Stat(filepath.Join(root, "runtime", "container", "provider-wrapper.sh")); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("wrapper mode = %v (%v), want it kept", info.Mode(), err)
	}
	fixture, _ := os.ReadFile(EnvFixturePath(root))
	for _, line := range []string{"name\tNEW_ONE\tpinned\n", "name\tnew_two\tpinned\n", "name\tPINNED_ONE\tpinned\n", "name\tSET_ONE\tset\n", "name\tLANG\tterminal\n", "name\tPAGER\tagent-reach\n", "name\tUV_THREADPOOL_SIZE\truntime\n", "name\tA-B\tunclassified\n", "\ndynamic\tkey\trecorded\t", "\nreason\trecorded\t" + envRecordedReason + "\n"} {
		if !strings.Contains(string(fixture), line) {
			t.Errorf("fixture lacks %q:\n%s", line, fixture)
		}
	}
	// The check sees each new pin and the recorded entry; only the held names fail it.
	err = CheckEnvInventory(root)
	if err == nil || strings.Contains(err.Error(), "NEW_ONE") || strings.Contains(err.Error(), "dynamic key") || !strings.Contains(err.Error(), "name A-B is not classified") {
		t.Errorf("CheckEnvInventory() = %v, want only the held entries", err)
	}
	// A second reconcile adds no pin twice.
	if _, err := ReconcileEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(root, "runtime", "container", "provider-wrapper.sh")); string(again) != string(wrapper) {
		t.Errorf("a second reconcile changed the wrapper:\n%s", again)
	}
	// Without exactly one marker in sanitize_gemini_sandbox_env, nothing is
	// pinned.
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.NEWER;`)
	for name, wrapper := range map[string]string{
		"no marker":      strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", "", 1),
		"two markers":    strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", envWrapperMarker+"\n"+envWrapperMarker+"\n", 1),
		"outside":        strings.Replace(strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", "", 1), "pin_runtime_env() {\n", "pin_runtime_env() {\n"+envWrapperMarker+"\n", 1),
		"no sanitize fn": strings.Replace(envInventoryWrapper, "sanitize_gemini_sandbox_env() {", "other() {", 1),
	} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), wrapper)
		if _, err := ReconcileEnvInventory(root, bundle); err == nil {
			t.Errorf("%s: ReconcileEnvInventory() = nil, want an error", name)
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

func TestRestampEnvInventory(t *testing.T) {
	t.Parallel()

	root := writeEnvInventoryRepo(t, envInventoryFixture)
	inv, err := ReadEnvInventory(root)
	if err != nil {
		t.Fatal(err)
	}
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
