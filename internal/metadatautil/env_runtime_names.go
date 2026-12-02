// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

// envHeldNames are names that bash, the dynamic loader or glibc read, so the
// reconcile never pins one: a pin is exported in the middle of the wrapper,
// so it changes the rest of the wrapper and every process that it starts. An
// empty POSIXLY_CORRECT turns on POSIX mode, an export of the readonly UID,
// EUID, PPID or BASH_VERSINFO stops the wrapper under set -e, and OPTIND,
// SECONDS, RANDOM or IFS change shell state. An empty LOCALDOMAIN clears the
// resolver search list, an empty MALLOC_ name can set a malloc tunable to
// zero, an empty SSL_CERT_FILE or OPENSSL_CONF names no file to OpenSSL, and
// an empty GIT_DIR points each git child at no repository. A new read of one waits for a review. The list holds every name that
// compgen -v and readonly -p show in a clean bash (a test checks the bash at
// hand) and the names that bash, ld.so, glibc and OpenSSL read from the
// environment; envHeldPrefixes covers the rest of their families and git.
//
// It holds no locale or Node names. glibc and bash read an empty LC_ name as
// unset, so a pin falls back to LANG, which the fixture passes as terminal,
// and the runtime sets no LC_ name. Node reads each of its own names, such as
// NODE_OPTIONS, as unset when it is empty, and a pin keeps a .env file from
// setting one. A locale or Node name that the runtime sets, such as TZ or
// NODE_EXTRA_CA_CERTS, waits as EnvRuntimeNames says.
var envHeldNames = []string{
	"CDPATH", "CHILD_MAX", "COLUMNS", "COPROC", "DIRSTACK", "EMACS", "ENV", "EPOCHREALTIME", "EPOCHSECONDS", "EUID",
	"EXECIGNORE", "FCEDIT", "FIGNORE", "FUNCNAME", "FUNCNEST", "GCONV_PATH", "GETCONF_DIR", "GLIBC_TUNABLES", "GLOBIGNORE",
	"GLOBSORT", "GROUPS", "HISTCMD", "HISTCONTROL", "HISTFILE", "HISTFILESIZE", "HISTIGNORE", "HISTSIZE", "HISTTIMEFORMAT",
	"HOSTALIASES", "HOSTFILE", "HOSTNAME", "HOSTTYPE", "IFS", "IGNOREEOF", "INPUTRC", "INSIDE_EMACS", "LINENO", "LINES",
	"LOCALDOMAIN", "LOCPATH", "MACHTYPE", "MAIL", "MAILCHECK", "MAILPATH", "MAPFILE", "NLSPATH", "OLDPWD", "OPTARG", "OPTERR",
	"OPTIND", "OSTYPE", "PATH", "PIPESTATUS", "POSIXLY_CORRECT", "PPID", "PROMPT_COMMAND", "PROMPT_DIRTRIM", "PS0", "PS1",
	"PS2", "PS3", "PS4", "PWD", "RANDOM", "REPLY", "RESOLV_HOST_CONF", "RES_OPTIONS", "SECONDS", "SHELL", "SHELLOPTS",
	"SHLVL", "SRANDOM", "SSL_CERT_DIR", "SSL_CERT_FILE", "TERM", "TEXTDOMAIN", "TEXTDOMAINDIR", "TIMEFORMAT", "TMOUT", "TZDIR", "UID", "_", "auto_resume",
	"histchars",
}

// envHeldPrefixes are the families of bash (BASH, BASHOPTS, BASH_ENV,
// BASH_COMPAT, BASH_XTRACEFD and the rest), its completion and readline
// state, git, the dynamic loader, glibc malloc and OpenSSL.
var envHeldPrefixes = []string{"BASH", "COMP_", "GIT_", "LD_", "MALLOC_", "OPENSSL_", "READLINE_"}

// envHeldName reports whether the reconcile must hold name rather than pin it.
func envHeldName(name string) bool {
	_, found := slices.BinarySearch(envHeldNames, name)
	return found || slices.ContainsFunc(envHeldPrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// envBaseImageNames are set by the Node base image of the Dockerfile, which
// the repository does not hold.
var envBaseImageNames = []string{"NODE_VERSION", "YARN_VERSION"}

var (
	envDockerStageRE  = regexp.MustCompile(`(?i)^FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?\s*$`)
	envDockerEnvRE    = regexp.MustCompile(`(?i)^ENV\s+(.*)$`)
	envLauncherRE     = regexp.MustCompile(`(?m)^[ \t]*-e[ \t]+"?([A-Za-z_][A-Za-z0-9_]*)(?:=|"?[ \t]*\\?$)`)
	envShellExportRE  = regexp.MustCompile(`(?m)^[ \t]*export[ \t]+([^\n;&|]*)`)
	envShellSourceRE  = regexp.MustCompile(`(?m)^[ \t]*(?:source|\.)[ \t]+/usr/local/libexec/workcell/([a-z0-9-]+\.sh)[ \t]*$`)
	envRustSetVarRE   = regexp.MustCompile(`\b(?:set_env_var|set_var)\(\s*"([A-Za-z_][A-Za-z0-9_]*)"`)
	envLauncherGlobs  = []string{"scripts/workcell", "scripts/lib/launcher/*.sh"}
	envRustLaunchGlob = []string{"runtime/container/rust/src/bin/*.rs", "runtime/container/rust/src/bin/common/*.rs"}
)

// EnvRuntimeNames returns the names that the runtime sets before the Gemini
// exec, as the repository sources show them: the ENV of the Dockerfile stages
// that the runtime image builds on or that build on it, each -e of the
// launcher, each name that the Rust provider launcher sets outside its tests,
// and each export of the entrypoint, of the provider wrapper outside
// sanitize_gemini_sandbox_env, and of the scripts that either one sources. A
// pin of one would blank a value that Gemini or the wrapper needs, so the
// reconcile holds a new read of one and the check fails on a pin of one.
func EnvRuntimeNames(root string) (map[string]bool, error) {
	names := map[string]bool{}
	for _, name := range envBaseImageNames {
		names[name] = true
	}
	read := func(rel string) (string, error) {
		data, err := rootio.ReadFileNoFollow(filepath.Join(root, rel), "runtime env source", envInventoryLimit*4)
		if err != nil {
			return "", fmt.Errorf("%s: %w", rel, err)
		}
		return string(data), nil
	}
	dockerfile, err := read("runtime/container/Dockerfile")
	if err != nil {
		return nil, err
	}
	if err := envDockerfileNames(dockerfile, "runtime", names); err != nil {
		return nil, fmt.Errorf("runtime/container/Dockerfile: %w", err)
	}
	for _, globs := range [][]string{envLauncherGlobs, envRustLaunchGlob} {
		files, err := envGlob(root, globs)
		if err != nil {
			return nil, err
		}
		for _, rel := range files {
			text, err := read(rel)
			if err != nil {
				return nil, err
			}
			re := envLauncherRE
			if strings.HasSuffix(rel, ".rs") {
				text, _, _ = strings.Cut(text, "#[cfg(test)]")
				re = envRustSetVarRE
			}
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				names[m[1]] = true
			}
		}
	}
	scripts := []string{"runtime/container/entrypoint.sh", "runtime/container/provider-wrapper.sh"}
	for i := 0; i < len(scripts); i++ {
		text, err := read(scripts[i])
		if err != nil {
			return nil, err
		}
		for _, m := range envShellSourceRE.FindAllStringSubmatch(text, -1) {
			if rel := "runtime/container/" + m[1]; !slices.Contains(scripts, rel) {
				scripts = append(scripts, rel)
			}
		}
		if before, rest, ok := strings.Cut(text, "\nsanitize_gemini_sandbox_env() {\n"); ok {
			_, after, _ := strings.Cut(rest, "\n}\n")
			text = before + "\n" + after
		}
		for _, m := range envShellExportRE.FindAllStringSubmatch(text, -1) {
			for _, word := range strings.Fields(m[1]) {
				if name, _, _ := strings.Cut(word, "="); isEnvName(name) {
					names[name] = true
				}
			}
		}
	}
	return names, nil
}

// envGlob lists the files under root that match each pattern, in order. It
// reads each directory through a no-follow parent, so a symlinked directory
// cannot redirect it.
func envGlob(root string, patterns []string) ([]string, error) {
	var files []string
	for _, pattern := range patterns {
		parent, _, err := rootio.OpenParentDirectoryNoFollow(filepath.Join(root, pattern))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pattern, err)
		}
		entries, err := parent.ReadDir(-1)
		parent.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pattern, err)
		}
		found := len(files)
		for _, entry := range entries {
			if ok, _ := filepath.Match(filepath.Base(pattern), entry.Name()); ok {
				files = append(files, filepath.Join(filepath.Dir(pattern), entry.Name()))
			}
		}
		if len(files) == found {
			return nil, fmt.Errorf("no file matches %s", pattern)
		}
	}
	return files, nil
}

// envDockerfileNames adds the ENV names of target, the stages it builds on
// and the stages that build on it.
func envDockerfileNames(dockerfile, target string, names map[string]bool) error {
	parents, env := map[string]string{}, map[string][]string{}
	stage := ""
	for _, line := range strings.Split(strings.ReplaceAll(dockerfile, "\\\n", " "), "\n") {
		line = strings.TrimSpace(line)
		if m := envDockerStageRE.FindStringSubmatch(line); m != nil {
			stage = m[2]
			if stage == "" {
				stage = fmt.Sprint("#", len(parents))
			}
			parents[stage] = m[1]
		} else if m := envDockerEnvRE.FindStringSubmatch(line); m != nil {
			fields := strings.Fields(m[1])
			if len(fields) > 0 && !strings.Contains(fields[0], "=") {
				fields = fields[:1] // the legacy ENV NAME value form
			}
			for _, field := range fields {
				if name, _, _ := strings.Cut(field, "="); isEnvName(name) {
					env[stage] = append(env[stage], name)
				}
			}
		}
	}
	if _, ok := parents[target]; !ok {
		return fmt.Errorf("no stage %s", target)
	}
	chain := func(stage string) []string {
		var stages []string
		for ; stage != "" && !slices.Contains(stages, stage); stage = parents[stage] {
			stages = append(stages, stage)
		}
		return stages
	}
	for stage := range parents {
		if slices.Contains(chain(stage), target) {
			for _, s := range chain(stage) {
				for _, name := range env[s] {
					names[name] = true
				}
			}
		}
	}
	return nil
}
