// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"maps"
	"os"
	"os/exec"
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

sanitize_provider_env() {
  export LD_PRELOAD=/lib/guard.so
}

sanitize_gemini_sandbox_env() {
  local env_name=""
  export PINNED_ONE=""
  for env_name in \
    LOOP_LOGS_ENDPOINT LOOP_TRACES_ENDPOINT \
    LOOP_LOGS_HEADERS LOOP_TRACES_HEADERS; do
    export "${env_name}="
  done
  # New Gemini env names: env-inventory reconcile pins each one below.
}

pin_runtime_env
sanitize_provider_env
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
	mustWriteText(t, filepath.Join(bundle, "notes.json"), "process.env.IGNORED;")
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
	// sets or pins each.
	root := writeEnvCheckRepo(t, strings.NewReplacer("name\tSET_ONE\tset\n", "", "dynamic\tkey\t", "dynamic\thook.env\trecorded\t1\t0123456789ab\ndynamic\tkey\t").Replace(envInventoryFixture)+reasons)
	bundle, wrapperPath := t.TempDir(), filepath.Join(root, "runtime", "container", "provider-wrapper.sh")
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM; process.env.NEW_ONE; process.env.new_two; process.env.PINNED_ONE; process.env.SET_ONE; process.env.LOOP_LOGS_HEADERS; process.env._; process.env.LANG; process.env.PAGER; process.env.LD_PRELOAD; process.env.IFS; process.env.POSIXLY_CORRECT; process.env.UID; process.env.LD_BIND_NOW; process.env.LIB_ONE; process.env.IMAGE_ONE; process.env["A-B"]; process.env[key]; process.env[other]; eval(code); spawn(c, { env: hook.env }); spawn(d, { env: tool.env });`)
	held, err := ReconcileEnvInventory(root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	// The test wrapper does not set TMPDIR, so it waits too. A bash, loader
	// or glibc name waits, and so does a name that the runtime sets, a
	// changed entry that a review classed, eval and an env object, recorded
	// or new.
	if want := []string{"name A-B", "name IFS", "name IMAGE_ONE", "name LD_BIND_NOW", "name LIB_ONE", "name POSIXLY_CORRECT", "name TMPDIR", "name UID", "dynamic env: hook.env", "dynamic env: tool.env", "dynamic eval(...)", "dynamic hook.env", "dynamic key", "dynamic tool.env"}; !slices.Equal(held, want) {
		t.Errorf("held = %q, want %q", held, want)
	}
	wrapper, _ := os.ReadFile(wrapperPath)
	for _, want := range []string{envWrapperMarker + "\n  unset -v GOOGLE_API_CERTIFICATE_CONFIG\n", "\n  unset -v NEW_ONE\n", "\n  unset -v new_two\n}", "-UV_THREADPOOL_SIZE", "-unset -v _\n", "-unset -v LD_PRELOAD", "-unset -v UID", "-unset -v LIB_ONE"} {
		if strings.HasPrefix(want, "-") == strings.Contains(string(wrapper), strings.TrimPrefix(want, "-")) {
			t.Errorf("wrapper lacks %q, or holds the standard name after a -:\n%s", want, wrapper)
		}
	}
	if info, err := os.Stat(wrapperPath); err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("wrapper mode = %v (%v), want it kept", info.Mode(), err)
	}
	fixture, _ := os.ReadFile(EnvFixturePath(root))
	for _, line := range []string{"name\tTERM\tui\n", "name\tNEW_ONE\tpinned\n", "name\tnew_two\tpinned\n", "name\tPINNED_ONE\tpinned\n", "name\tSET_ONE\tset\n", "name\tLD_PRELOAD\tset\n", "name\tLOOP_LOGS_HEADERS\tpinned\n", "name\t_\truntime\n", "name\tLANG\tterminal\n", "name\tPAGER\tagent-reach\n", "name\tUV_THREADPOOL_SIZE\truntime\n", "name\tA-B\tunclassified\n", "\ndynamic\tkey\tunclassified\t", "\ndynamic\thook.env\tunclassified\t", "\ndynamic\ttool.env\tunclassified\t", "\ndynamic\tother\trecorded\t", "\ndynamic\teval(...)\tunclassified\t", "\nreason\trecorded\t" + envRecordedReason + "\n", "\nreason\tspare\t"} {
		if !strings.Contains(string(fixture), line) {
			t.Errorf("fixture lacks %q:\n%s", line, fixture)
		}
	}
	// The check sees each new pin and the recorded entries; only the held entries fail it.
	err = CheckEnvInventory(root)
	if err == nil || strings.Contains(err.Error(), "NEW_ONE") || strings.Contains(err.Error(), "dynamic other") || !strings.Contains(err.Error(), "name A-B is not classified") {
		t.Errorf("CheckEnvInventory() = %v, want only the held entries", err)
	}
	// A second reconcile adds no pin twice.
	if _, err := ReconcileEnvInventory(root, bundle); err != nil {
		t.Fatal(err)
	} else if again, _ := os.ReadFile(wrapperPath); string(again) != string(wrapper) {
		t.Errorf("a second reconcile changed the wrapper:\n%s", again)
	}
	// While an entry waits, the unused reason spare stays; with nothing held,
	// the reconcile drops it.
	quiet := writeEnvCheckRepo(t, envInventoryFixture+reasons)
	mustWriteText(t, filepath.Join(quiet, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, "SET_ONE=1 exec", "SET_ONE=1 TMPDIR=/tmp exec", 1))
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM;`)
	if held, err := ReconcileEnvInventory(quiet, bundle); err != nil || len(held) != 0 {
		t.Fatalf("ReconcileEnvInventory() = %q, %v; want nothing held", held, err)
	} else if got, _ := os.ReadFile(EnvFixturePath(quiet)); strings.Contains(string(got), "reason\tspare\t") || !strings.Contains(string(got), "reason\tui\t") {
		t.Errorf("a reconcile with nothing held kept an unused reason or dropped a used one:\n%s", got)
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

// A pinned family keeps its class at a new fingerprint while the wrapper
// still pins it as the check requires, and waits for a review otherwise, as
// does a family that a review classed; a recorded family stays recorded.
// An env object is any key whose word names an env, and a spread or a field
// of an unknown value; the env of the process is not one.
func TestEnvObjectKey(t *testing.T) {
	t.Parallel()

	for key, object := range map[string]bool{
		": envVars }": true, ": environment }": true, "= childEnvironments ;": true, "( ENV_VARS2 )": true, ": vars }": true,
		"Object.keys(environ)": true, "Object.keys(envVars2)": true, "... o ,": true, ": o }": true, "{env} = hook": true, ": sandboxEnv }": true, "= p.env |": true,
		": process.env }": false, "= process.env ;": false, "Object.keys(process.env)": false, "{env} = process": false,
		"\"process\" handed out": false, "Function(...)": false, "$process[...]": false, ": process[\"env\"] }": false,
		"environment: y": true, "Env: e": true, "#env: e": true, "o.ENV": true, "o.env2": true, "o.envs": true, "env: cfg[...]": true, "[...] env?: q": true,
		"{myEnv} pattern": true, "cfg.variables": true, "env: process.env": true, "#availableCSSVariables: new Map()": true,
	} {
		if got := envObjectKey(key); got != object {
			t.Errorf("envObjectKey(%q) = %v, want %v", key, got, object)
		}
	}
}

func TestReconcileEnvInventoryKeepsPinnedFamilies(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ fixture, wrapper, want string }{
		"pinned":     {envInventoryFixture, envInventoryWrapper, "family\tLOOP_*_ENDPOINT\tpinned\t"},
		"unpinned":   {envInventoryFixture, strings.Replace(envInventoryWrapper, "LOOP_LOGS_ENDPOINT LOOP_TRACES_ENDPOINT", "OTHER", 1), "family\tLOOP_*_ENDPOINT\tunclassified\t"},
		"not pinned": {strings.Replace(envInventoryFixture, "family\tLOOP_*_ENDPOINT\tpinned", "family\tLOOP_*_ENDPOINT\tui", 1), envInventoryWrapper, "family\tLOOP_*_ENDPOINT\tunclassified\t"},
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
		// The check fails on a held family, and otherwise only on the
		// runtime names that this fixture has no reason for.
		if err := CheckEnvInventory(root); err == nil || strings.Contains(err.Error(), "family") != strings.Contains(c.want, "unclassified") {
			t.Errorf("%s: CheckEnvInventory() = %v, want a family problem only if held", name, err)
		}
	}
}

// writeEnvCheckRepo adds the provider wrapper to an inventory repository.
func writeEnvCheckRepo(t *testing.T, fixture string) string {
	t.Helper()
	root := writeEnvInventoryRepo(t, fixture)
	mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), envInventoryWrapper)
	for path, text := range envRuntimeSources {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(root, path), text)
	}
	return root
}

// envRuntimeSources are the files that EnvRuntimeNames reads, with one name
// that each way of setting a name sets, and names that it must not take.
var envRuntimeSources = map[string]string{
	"runtime/container/Dockerfile": "FROM node AS base\nENV IMAGE_ONE=1 IMAGE_TWO=\"a b\"\nFROM golang AS builder\nENV BUILDER_ONLY=1\nFROM base AS runtime\nENV LEGACY_ONE value\n" +
		"RUN x \\\n  ENV=no\n# a comment \\\nENV AFTER_COMMENT=1\nFROM runtime AS runtime-extra\nENV \\\n  EXTRA_ONE=1\nFROM base AS sibling\nENV SIBLING_ONLY=1\n" +
		"ENV BLANKS_ONE=1 \\ \t\n  BLANKS_TWO=1\r\nENV CRLF_ONE=1 \\\r\n  CRLF_TWO=1\r\nENV EMPTY_ONE=1 \\ \n\n \t\n  EMPTY_TWO=1\n" +
		"COPY runtime/container/lib.sh /usr/local/libexec/workcell/lib.sh\nCOPY runtime/container/dev.sh /usr/local/libexec/workcell/dev-wrapper.sh\n",
	"scripts/workcell": "#!/bin/bash\nDOCKER_RUN_BASE+=(\n  -e LAUNCH_ONE=\"${X}\"\n  -e \"LAUNCH_TWO=1\"\n)\n[[ -e NOT_A_NAME ]]\ngit cat-file -e \"${x}\"\n" +
		"args+=(--rm -e LAUNCH_FOUR --env LAUNCH_FIVE=1 --env=LAUNCH_SIX -eLAUNCH_SEVEN=1 \"-e\" \"LAUNCH_EIGHT=1\")\n" +
		"args+=(\n  -e\n  LAUNCH_NINE=1\n)\ndocker run --rm \\\n  --env \\\n  LAUNCH_TEN=1 image\nset -e\nnot_a_name\ncase x in\n  --env-file | -e) ;;\nesac\n",
	"scripts/lib/launcher/egress.sh": "args=(\n    -e LAUNCH_THREE\n)\n",
	"runtime/container/rust/src/bin/launcher.rs": "fn main() { launcher_common::set_env_var(\"RUST_ONE\", \"1\"); }\n#[cfg(test)]\nfn helper() { cmd.env(\"RUST_THREE\", \"1\"); }\n" +
		"fn spaced() { cmd.env (\"RUST_FIVE\", \"1\").env::<&str, &str>(\"RUST_SIX\", \"1\"); }\nfn run() { libc::execve(a.as_ptr(), argv.as_ptr(), environ.cast()); }\n" +
		"use std::env;\n// setenv is not called here\nfn ufcs() { Command::env(&mut cmd, \"RUST_UFCS\", std::env::var(\"X\").unwrap()); }\n" +
		"#[cfg(test)]\nmod tests {\n    fn t() { set_var(\"RUST_TEST_ONLY\", \"1\"); }\n}\nfn after() { cmd.env(\"RUST_FOUR\", \"1\"); }\n",
	"runtime/container/rust/src/bin/common/common.rs": "pub fn set_env_var(key: &str, value: &str) {\n    unsafe { env::set_var(key, value) };\n}\npub fn f() { unsafe { env::set_var(\"RUST_TWO\", \"x\") }; }\n",
	"runtime/container/entrypoint.sh":                 "#!/bin/bash\nsource /usr/local/libexec/workcell/lib.sh\nexport ENTRY_ONE=1\n# export COMMENT_ONLY=1\nexec /usr/local/libexec/workcell/dev-wrapper.sh\n",
	"runtime/container/dev.sh":                        "command export DEV_ONE=1\nbuiltin declare -x DEV_TWO\ncase x in a)CASE_ONE=1;; esac\nexec {FD_ONE}>/dev/null\n",
	"runtime/container/bin/node": "#!/bin/bash\nREAL=/usr/bin/node\nNODE_ONE=1 \"${REAL}\" \"$@\" &\nwait -n -p WAIT_ONE; compgen -A variable -V COMPGEN_ONE x\ncase \"$1\" in \"$x\") true ;; \"$y\" | *) \"$@\" &\nesac\n" +
		"[[ $x =~ [[:space:]]]] ]] && f <&\"$fd\"\ndeclare -a A=(\n  \"$x\"\n)\nexec \"$@\"\n",
	"runtime/container/lib.sh": "f() {\n  if true; then\n    export LIB_ONE=1 LIB_TWO\n  fi\n  for name in LOOP_ONE \\\n    LOOP_TWO; do\n    export \"${name}=x\"\n  done\n  local lower_one=\"read ${x}\"\n" +
		"  declare -gx DECL_ONE=1; typeset -x TYPESET_ONE; declare -a DECL_ARR=(a \"$b\") DECL_BARE\n  read -r -p \"${prompt}\" -a READ_ARR\n  PREFIX_ONE=1 exec true\n  env ENVCMD_ONE=1 true\n  printf -v PRINTF_ONE %s x\n  while IFS= read -r READ_ONE READ_TWO; do :; done <x\n" +
		"  mapfile -t MAP_ONE <x\n  ARR_ONE+=(1) ARR_TWO[3]=x\n  : \"${DEFAULT_ONE:=1}\"\n  (( MATH_ONE++ ))\n  getopts ab OPT_ONE\n  jq '(. >= 1)' x\n}\n" +
		"printf -vPRINTF_TWO %s x\nread -r -p \"$p\" -aREAD_THREE\ncase x in \".\" | \"..\") ;; esac\necho \"export\"\n",
}

// envRuntimeRefusals are forms that may set a name that the scan cannot read,
// by the file that holds them.
var envRuntimeRefusals = []struct{ path, text string }{
	{"runtime/container/lib.sh", "export \"${x}=1\"\n"},
	{"runtime/container/lib.sh", "for x in \"$@\"; do export \"$x\"; done\n"},
	{"runtime/container/lib.sh", "for x in A B; do :; done\nfor x in \"$@\"; do export \"${x}=1\"; done\n"},
	{"runtime/container/lib.sh", "for x in A B; do :; done\nread -r x\nexport \"${x}=1\"\n"},
	{"runtime/container/lib.sh", "f() { eval \"$1=x\"; }\n"},
	{"runtime/container/lib.sh", "coproc cat\n"},
	{"runtime/container/lib.sh", "declare -n ref=x\n"},
	{"runtime/container/lib.sh", "if true; then read -r \"$x\"; fi\n"},
	{"runtime/container/lib.sh", "printf -v \"$x\" y\n"},
	{"runtime/container/lib.sh", "command export \"$x=1\"\n"},
	{"runtime/container/lib.sh", "a)builtin declare \"$x\"\n"},
	{"runtime/container/lib.sh", "export {A,B}_X=1\n"},
	{"runtime/container/lib.sh", "(( $x = 1 ))\n"},
	{"runtime/container/lib.sh", "# a comment \\\nexport \"$x=1\"\n"},
	{"runtime/container/lib.sh", "y=\"a\n# b\"; export \"$x=1\"\n"},
	{"runtime/container/lib.sh", "cat <<EOF\nHEREDOC_ONE=1\nEOF\n"},
	{"runtime/container/lib.sh", "source <(printf 'X=1')\n"},
	{"runtime/container/dev.sh", "x() { . /tmp/x.sh; }\n"},
	{"runtime/container/entrypoint.sh", "source ./other.sh\n"},
	{"runtime/container/entrypoint.sh", "exec /usr/local/libexec/workcell/nope.sh\n"},
	{"runtime/container/Dockerfile", "FROM node AS runtime\nARG X\nENV ${X}=1\n"},
	{"runtime/container/Dockerfile", "FROM node AS runtime\n# no \\\nENV ${X}=1\n"},
	{"runtime/container/Dockerfile", "# escape=`\nFROM node AS runtime\n"},
	{"scripts/workcell", "args+=(\n  -e \"${name}=1\"\n)\n"},
	{"scripts/workcell", "args+=(--rm -e \"${name}=1\")\n"},
	{"scripts/workcell", "args+=(\"-e\" \"$name\")\n"},
	{"scripts/workcell", "docker run --rm -e$X image\n"},
	{"scripts/workcell", "docker run --env \"$x\" image\n"},
	{"scripts/workcell", "docker run --env-file env image\n"},
	{"scripts/workcell", "args+=(\n  -e\n  \"${name}=1\"\n)\n"},
	{"scripts/workcell", "args+=(\n  -e\n)\n"},
	{"scripts/workcell", "docker run -e \\\n  \"$X\" image\n"},
	{"scripts/workcell", "docker run -e \"$X\" image\n"},
	{"scripts/workcell", "docker run --env \\\r\n  \"$X\" image\n"},
	{"scripts/workcell", "docker run --env-file \\\n  env image\n"},
	{"scripts/workcell", "args+=(\n  --env-file\n  env\n)\n"},
	{"runtime/container/lib.sh", "\"export\" \"$x\"\n"},
	{"runtime/container/lib.sh", "\\export \"$x\"\n"},
	{"runtime/container/lib.sh", "$'declare' -x \"$x\"\n"},
	{"runtime/container/lib.sh", "\"command\" export \"$x=1\"\n"},
	{"runtime/container/lib.sh", "x=$(\"source\" /tmp/x.sh)\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { cmd.env(name, \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "const KEY: &str = \"X\";\nfn f() { cmd.env(KEY, \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { cmd.envs(vars); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { cmd.env (name, \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { cmd.env::<&str, &str>(KEY, \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { unsafe { libc::setenv(c\"X\".as_ptr(), c\"1\".as_ptr(), 1) }; }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { unsafe { libc::putenv(s.as_ptr() as *mut _) }; }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { unsafe { libc::execve(p.as_ptr(), argv.as_ptr(), envp.as_ptr()) }; }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { let e = environ.cast(); unsafe { libc::execve(p.as_ptr(), argv.as_ptr(), e) }; }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "#[cfg(test)]\nmod tests {\n    fn t() {}\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "use std::env::set_var as sv;\nfn f() { sv(\"X\", \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { let s = std::env::set_var::<&str, &str>; s(\"X\", \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { let p = libc::setenv; }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { Command::env(&mut c, KEY, \"1\"); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { Command::envs(&mut c, [(\"X\", \"1\")]); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { Command::env(&mut c); }\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { xs.map(Command::env); }\n"},
	{"runtime/container/lib.sh", "p=printf\n$p -v X %s x\n"},
	{"runtime/container/lib.sh", "f() { \"${1}\" X; }\n"},
	{"runtime/container/lib.sh", "r=/bin/read; r=read\n\"$r\" X\n"},
	{"runtime/container/lib.sh", "x=$(\"$@\")\n"},
	{"runtime/container/lib.sh", "if true; then $(printf read) X; fi\n"},
	{"runtime/container/lib.sh", "wait -p \"$x\"\n"},
	{"runtime/container/bin/node", "\"$@\" && true\n"},
	{"runtime/container/bin/node", "\"$@\" &&\n\ttrue\n"},
	{"runtime/container/bin/node", "\"$p\" X &\n"},
	{"runtime/container/bin/node", "r=/bin/$x\n\"$r\" X\n"},
	{"runtime/container/bin/node", "\"$q\" X\n"},
	{"runtime/container/rust/src/bin/launcher.rs", "fn f() { Command::envs(&mut c, \"X\", \"1\"); }\n"},
	{"runtime/container/lib.sh", "f() { :; }\nexport -f f\n"},
	{"runtime/container/entrypoint.sh", "declare -fx f\n"},
	{"runtime/container/lib.sh", "echo X=1 >>/etc/environment\n"},
	{"runtime/container/bin/node", "echo 'X=1' >> ~/.bashrc\n"},
	{"runtime/container/Dockerfile", "FROM node AS runtime\nRUN echo 'export X=1' >> /etc/profile.d/x.sh\n"},
}

func TestEnvRuntimeNames(t *testing.T) {
	t.Parallel()

	root := writeEnvCheckRepo(t, envInventoryFixture)
	names, err := EnvRuntimeNames(root)
	if err != nil {
		t.Fatal(err)
	}
	// The wrapper exports PATH, HOME and LD_PRELOAD outside
	// sanitize_gemini_sandbox_env; its pins are no runtime names.
	want := []string{"A", "AFTER_COMMENT", "ARR_ONE", "ARR_TWO", "BLANKS_ONE", "BLANKS_TWO", "BUILDER_ONLY", "CASE_ONE", "COMPGEN_ONE", "CRLF_ONE", "CRLF_TWO", "DECL_ARR", "DECL_BARE", "DECL_ONE", "DEFAULT_ONE", "DEV_ONE", "DEV_TWO", "EMPTY_ONE", "EMPTY_TWO", "ENTRY_ONE", "ENVCMD_ONE", "EXTRA_ONE",
		"FD_ONE", "HOME", "IFS", "IMAGE_ONE", "IMAGE_TWO", "LAUNCH_EIGHT", "LAUNCH_FIVE", "LAUNCH_FOUR", "LAUNCH_NINE", "LAUNCH_ONE", "LAUNCH_SEVEN", "LAUNCH_SIX", "LAUNCH_TEN", "LAUNCH_THREE", "LAUNCH_TWO",
		"LD_PRELOAD", "LEGACY_ONE", "LIB_ONE", "LIB_TWO", "LOOP_ONE", "LOOP_TWO", "MAP_ONE", "MATH_ONE", "NODE_ONE", "NODE_VERSION", "OPT_ONE", "PATH", "PREFIX_ONE", "PRINTF_ONE", "PRINTF_TWO", "READ_ARR",
		"READ_ONE", "READ_THREE", "READ_TWO", "REAL", "RUST_FIVE", "RUST_FOUR", "RUST_ONE", "RUST_SIX", "RUST_THREE", "RUST_TWO", "RUST_UFCS", "SET_ONE", "SIBLING_ONLY", "TYPESET_ONE", "WAIT_ONE", "YARN_VERSION", "env_name", "lower_one", "name"}
	if got := slices.Sorted(maps.Keys(names)); !slices.Equal(got, want) {
		t.Errorf("EnvRuntimeNames() = %q, want %q", got, want)
	}
	for _, refusal := range envRuntimeRefusals {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, refusal.path), refusal.text)
		if _, err := EnvRuntimeNames(root); err == nil || !strings.Contains(err.Error(), refusal.path) {
			t.Errorf("EnvRuntimeNames() with %s %q = %v, want an error", refusal.path, refusal.text, err)
		}
	}
	// Each source must be there.
	for path := range envRuntimeSources {
		root, bundle := writeEnvCheckRepo(t, envInventoryFixture), t.TempDir()
		if err := os.Remove(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(bundle, "a.js"), "process.env.TERM;")
		if _, err := ReconcileEnvInventory(root, bundle); err == nil || !strings.Contains(err.Error(), filepath.Dir(path)) || CheckEnvInventory(root) == nil {
			t.Errorf("reconcile or check without %s = nil, want an error", path)
		}
	}
}

// The reconcile pins no name that bash, the loader or glibc reads, and
// envHeldNames holds each name that a clean bash sets.
func TestEnvHeldNamesCoverBash(t *testing.T) {
	t.Parallel()

	if !slices.IsSorted(envHeldNames) {
		t.Error("envHeldNames is not sorted")
	}
	for i, names := range [][]string{{"LC_COLLATE", "NODE_OPTIONS", "GEMINI_X", "BAS", "XLD_", "GITHUB_TOKEN"}, {"POSIXLY_CORRECT", "UID", "EUID", "PPID", "BASH_VERSINFO", "BASH_ARGV0", "OPTIND", "SECONDS", "RANDOM", "BASH_COMPAT", "BASH_XTRACEFD", "EXECIGNORE", "HISTFILE", "HISTFILESIZE", "PROMPT_COMMAND", "TMOUT", "BASH_ENV", "LD_PRELOAD", "LD_BIND_NOW", "GLIBC_TUNABLES", "MALLOC_ARENA_MAX", "LOCALDOMAIN", "GCONV_PATH", "SSL_CERT_FILE", "OPENSSL_CONF", "GIT_DIR"}} {
		for _, name := range names {
			if envHeldName(name) != (i == 1) {
				t.Errorf("envHeldName(%s) = %v", name, i == 0)
			}
		}
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	cmd := exec.Command(bash, "--norc", "--noprofile", "-c", "compgen -v; readonly -p")
	cmd.Env = []string{}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	names := 0
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 && fields[0] == "declare" {
			line, _, _ = strings.Cut(fields[len(fields)-1], "=")
		}
		if isEnvName(line) {
			names++
			if !envHeldName(line) {
				t.Errorf("a clean bash sets %s, but envHeldNames lacks it", line)
			}
		}
	}
	if names < 30 {
		t.Errorf("read %d bash names, want the clean bash listing", names)
	}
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
	// A pin of a name that the wrapper or the runtime sets would blank it,
	// and a pin of a bash, loader or glibc name changes the wrapper.
	for name, why := range map[string]string{"HOME": "the wrapper sets", "LD_PRELOAD": "the wrapper sets", "SET_ONE": "the wrapper sets", "PATH": "the wrapper sets", "LIB_ONE": "the runtime sets", "EXTRA_ONE": "the runtime sets", "POSIXLY_CORRECT": "bash, the loader or glibc reads", "LD_BIND_NOW": "bash, the loader or glibc reads"} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", envWrapperMarker+"\n  unset -v "+name+"\n", 1))
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "pins "+name+", which "+why) {
			t.Errorf("CheckEnvInventory() = %v, want the pin of %s refused", err, name)
		}
	}
	// Under the marker, only unset -v NAME goes: an empty export reads as set.
	for _, line := range []string{`  export PINNED_TWO=""`, "  unset PINNED_TWO", "  unset -v PINNED_TWO OTHER", "  if true; then unset -v PINNED_TWO; fi"} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, envWrapperMarker+"\n", envWrapperMarker+"\n"+line+"\n", 1))
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "under its marker line") {
			t.Errorf("CheckEnvInventory() with %q = %v, want it refused", line, err)
		}
	}
	// Each function that sets a name must be defined and called.
	for _, fn := range []string{"pin_runtime_env", "sanitize_provider_env"} {
		root := writeEnvCheckRepo(t, envInventoryFixture)
		mustWriteText(t, filepath.Join(root, "runtime", "container", "provider-wrapper.sh"), strings.Replace(envInventoryWrapper, "\n"+fn+"\n", "\n", 1))
		if err := CheckEnvInventory(root); err == nil || !strings.Contains(err.Error(), "no "+fn+" function and call") {
			t.Errorf("CheckEnvInventory() = %v, want %s missing", err, fn)
		}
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

// A load of a package that the provider lockfile installs is no entry, and
// any other stays held: the reconcile never classes a load.
func TestEnvInventoryLockfileLoads(t *testing.T) {
	t.Parallel()

	root, bundle := writeEnvCheckRepo(t, envInventoryFixture), t.TempDir()
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM; require("@github/keytar");`)
	if inv, _, err := renderEnvInventory(root, bundle); err != nil || !slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Key == `load "@github/keytar"` }) {
		t.Errorf("renderEnvInventory() with no lockfile = %v, want the load held", err)
	}
	if err := os.MkdirAll(filepath.Join(root, filepath.Dir(envLockPath)), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(root, envLockPath), `{"packages": {"": {}, "node_modules/@github/keytar": {}, "node_modules/node-pty": {}, "node_modules/@google/gemini-cli": {}, "node_modules/node-pty/node_modules/inner": {}}}`)
	mustWriteText(t, filepath.Join(bundle, "a.js"), `process.env.TERM; process.env['"node-pty"']; require("@github/keytar"); require("node-pty/lib/x.js"); require("bufferutil"); require("inner");`)
	inv, _, err := renderEnvInventory(root, bundle)
	if err != nil {
		t.Fatal(err)
	}
	var loads []string
	for _, entry := range inv.Entries {
		if strings.HasPrefix(entry.Key, "load ") {
			loads = append(loads, entry.Key)
		}
	}
	if !slices.ContainsFunc(inv.Entries, func(e EnvInventoryEntry) bool { return e.Key == `"node-pty"` }) {
		t.Errorf("renderEnvInventory() entries = %v, want the name \"node-pty\" kept", inv.Entries)
	}
	if want := []string{`load "bufferutil"`, `load "inner"`}; !slices.Equal(loads, want) {
		t.Errorf("renderEnvInventory() loads = %q, want %q", loads, want)
	}
	for _, old := range []string{"", envClassRecorded, "outside-load"} {
		if got := envReconcileClass("dynamic", `load "bufferutil"`, old); got != "" {
			t.Errorf("envReconcileClass() of a load from %q = %q, want a review", old, got)
		}
	}
	mustWriteText(t, filepath.Join(root, envLockPath), `{"packages": [`)
	if _, _, err := renderEnvInventory(root, bundle); err == nil || !strings.Contains(err.Error(), envLockPath) {
		t.Errorf("renderEnvInventory() with a bad lockfile = %v, want an error", err)
	}
}

// TestCheckGeminiBin fails unless every bin of the package is the bundle the
// scan reads.
func TestCheckGeminiBin(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		json string
		ok   bool
	}{
		{`{"bin": "bundle/gemini.js"}`, true},
		{`{"bin": {"gemini": "bundle/gemini.js"}}`, true},
		{`{"bin": {"gemini": "bundle/gemini.js", "g": "bundle/gemini.js"}}`, true},
		{`{"bin": "LICENSE"}`, false},
		{`{"bin": "./bundle/gemini.js"}`, false},
		{`{"bin": {"gemini": "bundle/gemini.js", "x": "LICENSE"}}`, false},
		{`{"bin": {"gemini": 1}}`, false},
		{`{"bin": {}}`, false},
		{`{"name": "x"}`, false},
		{`{"bin": "bundle/gemini.js", "main": "LICENSE"}`, false},
		{`{"bin": "bundle/gemini.js", "exports": {".": "./LICENSE"}}`, false},
		{`{"bin": "bundle/gemini.js", "imports": {"#x": "./LICENSE"}}`, false},
		{`{"bin": "bundle/gemini.js", "imports": null}`, false},
	} {
		root := t.TempDir()
		mustWriteText(t, filepath.Join(root, "package.json"), tc.json)
		if err := CheckGeminiBin(filepath.Join(root, "bundle")); (err == nil) != tc.ok {
			t.Errorf("CheckGeminiBin() with %s = %v, want ok %v", tc.json, err, tc.ok)
		}
	}
	root := t.TempDir()
	mustWriteText(t, filepath.Join(root, "package.json"), `{"bin": "bundle/gemini.js"`)
	if err := CheckGeminiBin(filepath.Join(root, "bundle")); err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Errorf("CheckGeminiBin() with bad JSON = %v, want a JSON error", err)
	}
	if err := CheckGeminiBin(filepath.Join(t.TempDir(), "bundle")); err == nil {
		t.Error("CheckGeminiBin() with no package.json = nil, want an error")
	}
}
