// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEnvHeldNamesCoverBash(t *testing.T) {
	t.Parallel()

	if !slices.IsSorted(envHeldNames) {
		t.Error("envHeldNames is not sorted")
	}
	for i, names := range [][]string{{"LC_COLLATE", "NODE_OPTIONS", "GEMINI_X", "BAS", "XLD_", "GITHUB_TOKEN"}, {"POSIXLY_CORRECT", "UID", "EUID", "PPID", "BASH_VERSINFO", "BASH_ARGV0", "OPTIND", "SECONDS", "RANDOM", "BASH_COMPAT", "BASH_XTRACEFD", "EXECIGNORE", "HISTFILE", "PROMPT_COMMAND", "TMOUT", "BASH_ENV", "LD_PRELOAD", "LD_BIND_NOW", "GLIBC_TUNABLES", "MALLOC_ARENA_MAX", "LOCALDOMAIN", "GCONV_PATH", "SSL_CERT_FILE", "OPENSSL_CONF", "GIT_DIR"}} {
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

func TestEnvMentionedNames(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	wrapper := "sanitize_gemini_sandbox_env() {\n  export KEPT=\"\"\n" + envWrapperMarker + "\n  unset -v MARKER_ONE\n  unset -v MARKER_TWO\n  # after MARKER_THREE\n}\n"
	for rel, text := range map[string]string{
		"runtime/container/provider-wrapper.sh":            wrapper,
		"runtime/container/Dockerfile":                     "ENV DOCKER_ONE=1\n",
		"runtime/container/rust/src/lib.rs":                "std::env::var(\"RUST_ONE\")\n",
		"runtime/container/rust/vendor/x/lib.rs":           "VENDOR_ONE\n",
		"runtime/container/providers/package.json":         "{\"PROVIDER_ONE\": 1}\n",
		"runtime/container/control-plane-manifest.json":    "MANIFEST_ONE\n",
		"scripts/lib/launcher/run.sh":                      "docker run -e LAUNCH_ONE\n",
		"scripts/workcell":                                 "WORKCELL_ONE=1\n",
		"adapters/gemini/adapter.toml":                     "ADAPTER_ONE = 1\n",
		"runtime/container/providers-uncertified/x.json":   "UNCERTIFIED_ONE\n",
		"runtime/container/rust/fuzz/corpus/path":          "FUZZ_ONE\n",
		"runtime/container/rust/target/debug/build/output": "TARGET_ONE\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWriteText(t, filepath.Join(root, rel), text)
	}
	names, err := EnvMentionedNames(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"KEPT", "MARKER_THREE", "DOCKER_ONE", "RUST_ONE", "LAUNCH_ONE", "WORKCELL_ONE", "ADAPTER_ONE", "NODE_VERSION", "YARN_VERSION"} {
		if !names[name] {
			t.Errorf("EnvMentionedNames lacks %s", name)
		}
	}
	for _, name := range []string{"MARKER_ONE", "MARKER_TWO", "VENDOR_ONE", "PROVIDER_ONE", "MANIFEST_ONE", "UNCERTIFIED_ONE", "FUZZ_ONE", "TARGET_ONE"} {
		if names[name] {
			t.Errorf("EnvMentionedNames holds %s", name)
		}
	}
	// A symlinked source fails rather than names nothing.
	if err := os.Symlink(filepath.Join(root, "scripts", "workcell"), filepath.Join(root, "scripts", "lib", "link.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := EnvMentionedNames(root); err == nil {
		t.Error("EnvMentionedNames() with a symlinked source = nil, want an error")
	}
}
