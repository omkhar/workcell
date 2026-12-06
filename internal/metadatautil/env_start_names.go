// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/rootio"
)

// envHeldNames are names that bash, the dynamic loader, glibc or OpenSSL
// read, so the reconcile classes a new read of one start-env rather than pin
// it: an unset in the middle of the wrapper would change the rest of it and
// its children. An unset PATH stops command lookup, an unset LD_PRELOAD drops
// the exec guard, and an unset of the readonly UID stops the wrapper under
// set -e. The list holds every name of a clean bash (a test checks the bash at
// hand); envHeldPrefixes covers the rest of their families and git.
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

// envHeldName reports whether bash, the loader, glibc, OpenSSL or git owns name.
func envHeldName(name string) bool {
	_, found := slices.BinarySearch(envHeldNames, name)
	return found || slices.ContainsFunc(envHeldPrefixes, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
}

// envBaseImageNames are set by the Node base image, which the repository
// does not hold.
var envBaseImageNames = []string{"NODE_VERSION", "YARN_VERSION"}

// envMentionRoots are the sources that build, launch or run the container:
// a variable that one of them sets or reads appears in it as a word. The
// npm package lists of the providers name packages, not variables.
var (
	envMentionRoots = []string{"adapters/gemini", "runtime/container", "scripts/lib", "scripts/workcell"}
	envMentionSkip  = []string{
		"runtime/container/control-plane-manifest.json", "runtime/container/providers",
		"runtime/container/providers-uncertified", "runtime/container/rust/fuzz", "runtime/container/rust/target",
		"runtime/container/rust/vendor",
	}
	envWordRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// EnvMentionedNames returns each word of the sources that build, launch or
// run the container, without the pins under envWrapperMarker. It holds more
// than the names that the runtime sets or reads, which only means fewer pins:
// a name that it holds keeps its start value, which Workcell gives.
func EnvMentionedNames(root string) (map[string]bool, error) {
	names := map[string]bool{}
	for _, name := range envBaseImageNames {
		names[name] = true
	}
	for _, rel := range envMentionRoots {
		err := filepath.WalkDir(filepath.Join(root, rel), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			relPath, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if slices.Contains(envMentionSkip, filepath.ToSlash(relPath)) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			} else if d.IsDir() {
				return nil
			}
			data, err := rootio.ReadFileNoFollow(path, "runtime env source", envInventoryLimit*4)
			if err != nil {
				return err
			}
			text := string(data)
			if filepath.ToSlash(relPath) == "runtime/container/provider-wrapper.sh" {
				text = envWithoutMarkerPins(text)
			}
			for _, word := range envWordRE.FindAllString(text, -1) {
				names[word] = true
			}
			return nil
		})
		// A source that the tree does not hold names nothing.
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
	}
	return names, nil
}

// envWithoutMarkerPins drops the unset lines that follow envWrapperMarker.
func envWithoutMarkerPins(wrapper string) string {
	before, block, ok := strings.Cut(wrapper, envWrapperMarker+"\n")
	if !ok {
		return wrapper
	}
	for envMarkerPinLineRE.MatchString(block) {
		_, block, _ = strings.Cut(block, "\n")
	}
	return before + block
}

var envMarkerPinLineRE = regexp.MustCompile(`^  unset -v [A-Za-z_][A-Za-z0-9_]*\n`)

// envStartName reports whether the reconcile must class name start-env
// rather than pin it, and why.
func envStartName(name string, mentioned map[string]bool) string {
	switch {
	case !isEnvName(name):
		return "bash cannot hold it"
	case envHeldName(name):
		return "bash, the loader, glibc, OpenSSL or git owns it"
	case mentioned[name]:
		return "a Workcell source names it"
	}
	return ""
}
