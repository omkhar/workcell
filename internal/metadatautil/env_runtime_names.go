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
// reconcile never pins one: a pin unsets it in the middle of the wrapper, so
// it changes the rest of the wrapper and every process that it starts. An
// unset PATH stops command lookup, an unset LD_PRELOAD drops the exec guard,
// an unset POSIXLY_CORRECT can turn POSIX mode off, an unset of the readonly
// UID, EUID, PPID or BASH_VERSINFO fails and stops the wrapper under set -e,
// and an unset OPTIND, SECONDS, RANDOM or LINENO loses its meaning to bash.
// An unset SSL_CERT_FILE, OPENSSL_CONF or GIT_DIR drops a value that the
// runtime may set. A new read of one waits for a review. The list holds every
// name that compgen -v and readonly -p show in a clean bash (a test checks
// the bash at hand) and the names that bash, ld.so, glibc and OpenSSL read
// from the environment; envHeldPrefixes covers the rest of their families and
// git.
//
// It holds no locale or Node names. An unset LC_ name falls back to LANG,
// which the fixture passes as terminal, and the runtime sets no LC_ name. An
// unset Node name, such as NODE_OPTIONS, leaves Node at its default, and the
// env guard keeps a .env file from setting one. A locale or Node name that
// the runtime sets, such as TZ or NODE_EXTRA_CA_CERTS, waits as
// EnvRuntimeNames says.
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
	envLauncherRE     = regexp.MustCompile(`(?m)(?:^|[ \t(])(-e|--env|--env-file)(?:[ \t]+|=)(["']?)(\$|[A-Za-z_][A-Za-z0-9_]*)`)
	envShellSourceRE  = regexp.MustCompile(`(?m)^[ \t]*(?:source|\.)[ \t]+([^=|<>!&\s]\S*)`)
	envShellLibRE     = regexp.MustCompile(`^/usr/local/libexec/workcell/([a-z0-9-]+\.sh)$`)
	envRustSetVarRE   = regexp.MustCompile(`\b(?:set_env_var|set_var)\(\s*"([A-Za-z_][A-Za-z0-9_]*)"`)
	envLauncherGlobs  = []string{"scripts/workcell", "scripts/lib/launcher/*.sh"}
	envRustLaunchGlob = []string{"runtime/container/rust/src/bin/*.rs", "runtime/container/rust/src/bin/common/*.rs"}
)

// EnvRuntimeNames returns the names that the runtime sets before the Gemini
// exec, as the repository sources show them: the ENV of the Dockerfile stages
// that the runtime image builds on or that build on it, each -e of the
// launcher, each name that the Rust provider launcher sets outside its tests,
// and each variable that the entrypoint, the provider wrapper outside the pins
// of sanitize_gemini_sandbox_env, or a script that either one sources assigns
// in any form (envShellNames). A pin of one would unset a value that Gemini or
// the wrapper needs, so the reconcile holds a new read of one and the check
// fails on a pin of one. A form that names no fixed variable, such as an ENV
// key with an ARG in it, -e "$NAME", --env-file or eval, is an error.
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
			if strings.HasSuffix(rel, ".rs") {
				text, _, _ = strings.Cut(text, "#[cfg(test)]")
				for _, m := range envRustSetVarRE.FindAllStringSubmatch(text, -1) {
					names[m[1]] = true
				}
				continue
			}
			for _, at := range envLauncherRE.FindAllStringSubmatchIndex(text, -1) {
				// The launcher writes a docker -e at the start of a line or of
				// an array, or after another option; one after another word
				// may belong to that command, such as git cat-file -e.
				prev := text[strings.LastIndexByte(text[:at[2]], '\n')+1 : at[2]]
				if words := strings.FieldsFunc(prev, func(r rune) bool { return r == ' ' || r == '\t' || r == '(' }); len(words) > 0 && !strings.HasSuffix(prev, "(") {
					prev = words[len(words)-1]
				} else {
					prev = "-"
				}
				switch flag, quote, name := text[at[2]:at[3]], text[at[4]:at[5]], text[at[6]:at[7]]; {
				case slices.Contains([]string{"[[", "[", "!", "||", "&&", "test"}, prev): // a file test
				case flag == "--env-file" || name == "$" && quote != "'" && (flag == "--env" || strings.HasPrefix(prev, "-")):
					return nil, fmt.Errorf("%s: %s %s%s names no fixed env name", rel, flag, quote, name)
				case name != "$":
					names[name] = true
				}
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
			lib := envShellLibRE.FindStringSubmatch(m[1])
			if lib == nil {
				return nil, fmt.Errorf("%s: it sources %s, which the scan cannot read", scripts[i], m[1])
			}
			if rel := "runtime/container/" + lib[1]; !slices.Contains(scripts, rel) {
				scripts = append(scripts, rel)
			}
		}
		if before, rest, ok := strings.Cut(text, "\nsanitize_gemini_sandbox_env() {\n"); ok {
			body, after, _ := strings.Cut(rest, "\n}\n")
			text = before + "\n" + after
			for line := range strings.Lines(body) {
				if strings.HasPrefix(line, "  local ") {
					text += line // its pins are names that Gemini reads, but not its locals
				}
			}
		}
		if err := envShellNames(text, names); err != nil {
			return nil, fmt.Errorf("%s: %w", scripts[i], err)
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
				name, _, _ := strings.Cut(field, "=")
				if strings.Contains(name, "$") {
					return fmt.Errorf("ENV %s names no fixed env name", name)
				}
				if isEnvName(name) {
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

var (
	envShellAssignRE  = regexp.MustCompile("(?m)(?:^|[\\s;&|(!{`\"'])([A-Za-z_][A-Za-z0-9_]*)(?:\\[[^]\\n]*\\])?\\+?=")
	envShellDefaultRE = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):?=`)
	envShellArithRE   = regexp.MustCompile(`\(\(([^()]*)\)\)`)
	envShellMathSetRE = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$)|([A-Za-z_][A-Za-z0-9_]*)[ \t]*(?:\+\+|--)|(?:\+\+|--)[ \t]*([A-Za-z_][A-Za-z0-9_]*)`)
	envShellCommandRE = regexp.MustCompile("(?m)(?:^|[;&|({!`]|\\b(?:then|do|else|while|until|if|elif|time)[ \\t])[ \\t]*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*[ \\t]+)*(declare|typeset|local|export|readonly|read|mapfile|readarray|printf|getopts|for|select|let|eval)(?:[ \\t]+|$)")
	envShellDynamicRE = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?(?:=|$)`)
)

// envShellNames adds each variable that script assigns: an assignment word
// (NAME=, NAME+=, NAME[i]=), alone, before a command or in an array, a
// ${NAME:=} default, an arithmetic assignment, and each name that declare,
// typeset, local, export, readonly, read, mapfile, readarray, printf -v,
// getopts, for or select sets. It reads the text, comments aside, rather than
// the commands that run, so it may hold a name too many, never one too few.
// A name that a declaration takes from a variable must come from the literal
// list of a for loop; any other, a nameref and eval are errors.
func envShellNames(script string, names map[string]bool) error {
	var code strings.Builder
	for line := range strings.Lines(strings.ReplaceAll(script, "\\\n", " ")) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code.WriteString(line)
		}
	}
	text := code.String()
	for _, m := range envShellAssignRE.FindAllStringSubmatch(text, -1) {
		names[m[1]] = true
	}
	for _, m := range envShellDefaultRE.FindAllStringSubmatch(text, -1) {
		names[m[1]] = true
	}
	math := func(expr string) {
		for _, m := range envShellMathSetRE.FindAllStringSubmatch(expr, -1) {
			names[m[1]+m[2]+m[3]] = true
		}
	}
	for _, m := range envShellArithRE.FindAllStringSubmatch(text, -1) {
		math(m[1])
	}
	loops := map[string][]string{} // the literal list of each for variable; nil when one is not literal
	for _, at := range envShellCommandRE.FindAllStringSubmatchIndex(text, -1) {
		command, words := text[at[2]:at[3]], envShellWords(text[at[1]:])
		// add adds the name that word assigns, or the names of the loop list
		// of the variable that it starts with.
		add := func(word string) error {
			if !strings.HasPrefix(word, "$") {
				name, _, _ := strings.Cut(word, "=")
				name, _, _ = strings.Cut(strings.TrimSuffix(name, "+"), "[")
				if isEnvName(name) {
					names[name] = true
				}
				return nil
			}
			m := envShellDynamicRE.FindStringSubmatch(word)
			if m == nil || loops[m[1]] == nil {
				return fmt.Errorf("%s %s names no fixed variable", command, word)
			}
			for _, name := range loops[m[1]] {
				names[name] = true
			}
			return nil
		}
		// argOptions take the next word as a value; read -a takes a name,
		// which the next pass reads as any other word.
		argOptions := map[string]string{"read": "dinNptu", "mapfile": "dnOsuCc", "readarray": "dnOsuCc"}[command]
		switch command {
		case "eval":
			return fmt.Errorf("eval may assign any variable")
		case "let":
			math(strings.Join(words, " "))
			continue
		case "for", "select":
			if len(words) > 0 && isEnvName(words[0]) {
				names[words[0]] = true
				if len(words) > 1 && words[1] == "in" && !slices.ContainsFunc(words[2:], func(w string) bool { return !isEnvName(w) }) {
					loops[words[0]] = append(slices.Clone(words[2:]), loops[words[0]]...)
				} else {
					loops[words[0]] = nil
				}
			}
			continue
		case "printf", "getopts":
			if command == "printf" && (len(words) < 2 || words[0] != "-v") || command == "getopts" && len(words) < 2 {
				continue
			}
			words = words[1:2]
		}
		for i := 0; i < len(words); i++ {
			word := words[i]
			switch {
			case strings.HasPrefix(word, "-") || strings.HasPrefix(word, "+"):
				if slices.Contains([]string{"declare", "typeset", "local"}, command) && strings.Contains(word, "n") {
					return fmt.Errorf("%s %s makes a nameref", command, word)
				}
				if strings.Contains(argOptions, word[len(word)-1:]) {
					i++
				}
			default:
				if err := add(word); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// envShellWords returns the words of the command at the start of text,
// without their quotes, up to its end: a newline, ;, &, |, ), a redirection or
// a comment outside quotes and substitutions.
func envShellWords(text string) []string {
	var words []string
	var word strings.Builder
	quote, depth, open := byte(0), 0, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteByte(c)
			}
			continue
		case c == '\\' && i+1 < len(text):
			i++
			word.WriteByte(text[i])
		case c == '\'' || c == '"':
			quote = c
		case c == '(' || c == '{' && i > 0 && text[i-1] == '$':
			depth++
			word.WriteByte(c)
		case depth > 0 && (c == ')' || c == '}'):
			depth--
			word.WriteByte(c)
		case depth > 0:
			word.WriteByte(c)
		case strings.IndexByte("\n;&|)<>", c) >= 0 || c == '#' && !open:
			i = len(text)
		case c == ' ' || c == '\t':
			if open {
				words = append(words, word.String())
				word.Reset()
			}
			open = false
			continue
		default:
			word.WriteByte(c)
		}
		open = open || i < len(text)
	}
	if open {
		words = append(words, word.String())
	}
	return words
}
