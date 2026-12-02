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

// envHeldNames are names that bash, the dynamic loader, glibc or OpenSSL
// read, so the reconcile holds a new read of one rather than pin it: an unset
// in the middle of the wrapper would change the rest of it and its children.
// An unset PATH stops command lookup, an unset LD_PRELOAD drops the exec
// guard, and an unset of the readonly UID stops the wrapper under set -e. The
// list holds every name of a clean bash (a test checks the bash at hand);
// envHeldPrefixes covers the rest of their families and git. An unset locale
// or Node name falls back to a default, so neither is held unless the runtime
// sets it (EnvRuntimeNames).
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

// envBaseImageNames are set by the Node base image, which the repository
// does not hold.
var envBaseImageNames = []string{"NODE_VERSION", "YARN_VERSION"}

var (
	envDockerEnvRE    = regexp.MustCompile(`(?im)^[ \t]*ENV[ \t]+(.*)$`)
	envDockerEscRE    = regexp.MustCompile(`(?im)^[ \t]*#[ \t]*escape[ \t]*=`)
	envDockerCopyRE   = regexp.MustCompile(`(?m)^COPY[ \t]+runtime/container/(\S+)[ \t]+/usr/local/libexec/workcell/(\S+)[ \t]*$`)
	envLauncherRE     = regexp.MustCompile(`(?m)(?:^|[ \t(])["']?(--env-file|--env|-e)["']?(?:[ \t]+|=|)(["']?)(\$|[A-Za-z_][A-Za-z0-9_]*)`)
	envShellLibRE     = regexp.MustCompile(`/usr/local/libexec/workcell/([A-Za-z0-9_.-]+\.sh)\b`)
	envRustEnvRE      = regexp.MustCompile(`(?:\bset_env_var|\bset_var|\.envs?)\(\s*([^,)]*)`)
	envRustTestsRE    = regexp.MustCompile(`(?m)^#\[cfg\(test\)\]\nmod [a-z_]+ \{\n`)
	envLauncherGlobs  = []string{"scripts/workcell", "scripts/lib/launcher/*.sh"}
	envRustLaunchGlob = []string{"runtime/container/rust/src/bin/*.rs", "runtime/container/rust/src/bin/common/*.rs"}
)

// EnvRuntimeNames returns the names that the runtime may set before the
// Gemini exec, as the repository sources show them: each ENV of the
// Dockerfile, each -e of the launcher, each name that the Rust provider
// launcher sets outside its test modules, and each variable that the
// entrypoint, the provider wrapper outside the pins of
// sanitize_gemini_sandbox_env, or a script that either runs or sources (as the
// COPY lines of the Dockerfile map it) assigns (envShellNames). A pin of one
// would unset a value that Gemini or the wrapper needs, so the reconcile holds
// a new read of one and the check fails on a pin of one. A form that names no
// fixed variable, such as an ENV key with an ARG in it, -e "$NAME",
// --env-file, a Rust env call with a variable name or eval, is an error.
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
	} else if err := envDockerfileNames(dockerfile, names); err != nil {
		return nil, fmt.Errorf("runtime/container/Dockerfile: %w", err)
	}
	for _, globs := range [][]string{envLauncherGlobs, envRustLaunchGlob} {
		files, err := envGlob(root, globs)
		if err != nil {
			return nil, err
		}
		for _, rel := range files {
			text, err := read(rel)
			if err == nil && strings.HasSuffix(rel, ".rs") {
				err = envRustNames(text, names)
			} else if err == nil {
				err = envLauncherNames(text, names)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", rel, err)
			}
		}
	}
	copies := map[string]string{}
	for _, m := range envDockerCopyRE.FindAllStringSubmatch(dockerfile, -1) {
		copies[m[2]] = "runtime/container/" + m[1]
	}
	scripts := []string{"runtime/container/entrypoint.sh", "runtime/container/provider-wrapper.sh"}
	for i := 0; i < len(scripts); i++ {
		text, err := read(scripts[i])
		if err != nil {
			return nil, err
		}
		for _, m := range envShellLibRE.FindAllStringSubmatch(text, -1) {
			if rel, ok := copies[m[1]]; !ok {
				return nil, fmt.Errorf("%s: no COPY of the Dockerfile writes %s", scripts[i], m[0])
			} else if !slices.Contains(scripts, rel) {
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

// envRustNames adds the name of each Rust call that sets or passes an env
// name, test modules aside. A name that is not a string literal is an error,
// outside set_env_var itself.
func envRustNames(text string, names map[string]bool) error {
	for at := envRustTestsRE.FindStringIndex(text); at != nil; at = envRustTestsRE.FindStringIndex(text) {
		end := strings.Index(text[at[1]:], "\n}\n")
		if end < 0 {
			return fmt.Errorf("a test module with no end")
		}
		text = text[:at[0]] + text[at[1]+end+3:]
	}
	if before, rest, ok := strings.Cut(text, "fn set_env_var("); ok {
		_, after, _ := strings.Cut(rest, "\n}\n")
		text = before + after
	}
	for _, m := range envRustEnvRE.FindAllStringSubmatch(text, -1) {
		name, ok := strings.CutPrefix(strings.TrimSpace(m[1]), `"`)
		if name, ok = strings.CutSuffix(name, `"`); !ok || !isEnvName(name) {
			return fmt.Errorf("%s names no fixed env name", m[0])
		}
		names[name] = true
	}
	return nil
}

// envLauncherNames adds the name of each docker -e or --env of the launcher.
// A -e at the start of a line or of an array, or after another option, is a
// docker one; one after a test word tests a file, and one after another word
// may belong to that command, such as git cat-file -e. A name that is a
// variable and --env-file are errors.
func envLauncherNames(text string, names map[string]bool) error {
	for _, at := range envLauncherRE.FindAllStringSubmatchIndex(text, -1) {
		prev := strings.TrimRight(text[strings.LastIndexByte(text[:at[2]], '\n')+1:at[2]], " \t\"'")
		if words := strings.FieldsFunc(prev, func(r rune) bool { return r == ' ' || r == '\t' || r == '(' }); len(words) > 0 && !strings.HasSuffix(prev, "(") {
			prev = words[len(words)-1]
		} else {
			prev = "-"
		}
		switch flag, quote, name := text[at[2]:at[3]], text[at[4]:at[5]], text[at[6]:at[7]]; {
		case slices.Contains([]string{"[[", "[", "!", "||", "&&", "test"}, prev):
		case flag == "--env-file" || name == "$" && quote != "'" && (flag == "--env" || strings.HasPrefix(prev, "-")):
			return fmt.Errorf("%s %s%s names no fixed env name", flag, quote, name)
		case name != "$":
			names[name] = true
		}
	}
	return nil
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

// envDockerfileNames adds each ENV name of the Dockerfile, in any stage. It
// drops comment lines before it joins continued lines, as Docker does, and
// refuses an escape directive, which changes the continuation.
func envDockerfileNames(dockerfile string, names map[string]bool) error {
	if envDockerEscRE.MatchString(dockerfile) {
		return fmt.Errorf("an escape directive changes the line continuation")
	}
	var code strings.Builder
	for line := range strings.Lines(dockerfile) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code.WriteString(line)
		}
	}
	for _, m := range envDockerEnvRE.FindAllStringSubmatch(strings.ReplaceAll(code.String(), "\\\n", " "), -1) {
		fields := strings.Fields(m[1])
		if len(fields) > 0 && !strings.Contains(fields[0], "=") {
			fields = fields[:1] // the legacy ENV NAME value form
		}
		for _, field := range fields {
			if name, _, _ := strings.Cut(field, "="); strings.Contains(name, "$") {
				return fmt.Errorf("ENV %s names no fixed env name", name)
			} else if isEnvName(name) {
				names[name] = true
			}
		}
	}
	return nil
}

var (
	envShellAssignRE  = regexp.MustCompile("(?m)(?:^|[\\s;&|()!{`\"'])([A-Za-z_][A-Za-z0-9_]*)(?:\\[[^]\\n]*\\])?\\+?=")
	envShellDefaultRE = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):?=`)
	envShellFdRE      = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}[<>]`)
	envShellArithRE   = regexp.MustCompile(`\(\(([^()]*)\)\)`)
	envShellMathSetRE = regexp.MustCompile(`(\$\{?)?([A-Za-z_][A-Za-z0-9_]*)\}?[ \t]*(?:(?:[-+*/%&|^]|<<|>>)?=(?:[^=]|$)|\+\+|--)|(?:\+\+|--)[ \t]*(\$\{?)?([A-Za-z_][A-Za-z0-9_]*)`)
	envShellCommandRE = regexp.MustCompile("(?m)(?:^|[;&|(){!`]|\\b(?:then|do|else|while|until|if|elif|time|command|builtin)[ \\t])[ \\t]*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*[ \\t]+)*(declare|typeset|local|export|readonly|read|mapfile|readarray|printf|getopts|for|select|let|eval|coproc|source|\\.)(?:[ \\t]+|$)")
	envShellDynamicRE = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$`)
)

// envShellNames adds each variable that script assigns in any form: NAME=,
// NAME+= or NAME[i]= anywhere, ${NAME:=}, {NAME}>, an arithmetic assignment,
// and each name that a declaration, read, mapfile, printf -v, getopts, for or
// select sets, also after command or builtin. It reads the text, comments
// aside, rather than the commands that run, so it may hold a name too many,
// never one too few. It refuses a form that may set a variable that the text
// does not spell: eval, coproc (it sets NAME_PID), a nameref, a source of a
// script that the scan does not read, an arithmetic assignment through $, and
// a declaration or read whose name holds a $ or a brace. "$V" alone may name
// one if V loops over a literal list of names and nothing else sets V.
func envShellNames(script string, names map[string]bool) error {
	script, err := envShellCode(script)
	if err != nil {
		return err
	}
	tainted, loops := map[string]bool{}, map[string][]string{}
	for _, at := range envShellAssignRE.FindAllStringSubmatchIndex(script, -1) {
		name, rest := script[at[2]:at[3]], strings.TrimPrefix(strings.TrimPrefix(script[at[1]:], `""`), `''`)
		names[name] = true
		tainted[name] = tainted[name] || rest != "" && !strings.ContainsAny(rest[:1], " \t\n;&|)")
	}
	for _, re := range []*regexp.Regexp{envShellDefaultRE, envShellFdRE} {
		for _, m := range re.FindAllStringSubmatch(script, -1) {
			names[m[1]], tainted[m[1]] = true, true
		}
	}
	math := func(expr string) error {
		for _, m := range envShellMathSetRE.FindAllStringSubmatch(expr, -1) {
			if m[1]+m[3] != "" {
				return fmt.Errorf("an arithmetic assignment through %s%s names no fixed variable", m[1]+m[3], m[2]+m[4])
			}
			names[m[2]+m[4]], tainted[m[2]+m[4]] = true, true
		}
		return nil
	}
	for _, m := range envShellArithRE.FindAllStringSubmatch(script, -1) {
		if err := math(m[1]); err != nil {
			return err
		}
	}
	var declarations [][]string // each command, then its names
	for _, at := range envShellCommandRE.FindAllStringSubmatchIndex(script, -1) {
		command, words := script[at[2]:at[3]], envShellWords(script[at[1]:])
		switch command {
		case "eval", "coproc":
			return fmt.Errorf("%s may set any variable", command)
		case "source", ".":
			if rest := strings.TrimLeft(script[at[1]:], " \t"); rest == "" || strings.ContainsAny(rest[:1], "\n>|)&;=") {
				continue // no command, such as jq's (. >= 1)
			}
			if len(words) == 0 || envShellLibRE.FindString(words[0]) != words[0] {
				return fmt.Errorf("%s %s runs a script that the scan does not read", command, strings.Join(words, " "))
			}
			continue
		case "let":
			if err := math(strings.Join(words, " ")); err != nil {
				return err
			}
			continue
		case "for", "select":
			if len(words) > 0 && isEnvName(words[0]) {
				names[words[0]] = true
				if len(words) > 1 && words[1] == "in" && !slices.ContainsFunc(words[2:], func(w string) bool { return !isEnvName(w) }) {
					loops[words[0]] = append(loops[words[0]], words[2:]...)
				} else {
					tainted[words[0]] = true
				}
			}
			continue
		case "printf", "getopts":
			if command == "printf" && (len(words) < 2 || words[0] != "-v") || command == "getopts" && len(words) < 2 {
				continue
			}
			words = words[1:2]
		}
		// argOptions take the next word as a value; read -a takes a name,
		// which the next pass reads as any other word.
		argOptions := map[string]string{"read": "dinNptu", "mapfile": "dnOsuCc", "readarray": "dnOsuCc"}[command]
		var targets []string
		for i := 0; i < len(words); i++ {
			if word := words[i]; len(word) < 2 || !strings.ContainsAny(word[:1], "-+") {
				targets = append(targets, word)
			} else if slices.Contains([]string{"declare", "typeset", "local"}, command) && strings.Contains(word, "n") {
				return fmt.Errorf("%s %s makes a nameref", command, word)
			} else if strings.ContainsAny(argOptions, word[len(word)-1:]) {
				i++
			}
		}
		if !slices.Contains([]string{"declare", "typeset", "local", "export", "readonly"}, command) {
			for _, word := range targets {
				tainted[word] = true
			}
		}
		declarations = append(declarations, append([]string{command}, targets...))
	}
	for _, d := range declarations {
		for _, word := range d[1:] {
			name, _, _ := strings.Cut(word, "=")
			name, _, _ = strings.Cut(strings.TrimSuffix(name, "+"), "[")
			if m := envShellDynamicRE.FindStringSubmatch(name); m != nil && loops[m[1]] != nil && !tainted[m[1]] {
				for _, name := range loops[m[1]] {
					names[name] = true
				}
			} else if strings.ContainsAny(name, "${}`*?") {
				return fmt.Errorf("%s %s names no fixed variable", d[0], word)
			} else if isEnvName(name) {
				names[name] = true
			}
		}
	}
	return nil
}

// envShellCode blanks each comment of script: a # at the start of a word,
// outside quotes, to the end of its line, so a \ at its end continues
// nothing. It refuses a here-document, whose lines it cannot tell from code.
func envShellCode(script string) (string, error) {
	code, quote := []byte(script), byte(0)
	for i := 0; i < len(code); i++ {
		switch c := code[i]; {
		case quote == '\'':
			quote = map[bool]byte{true: quote}[c != '\'']
		case c == '\\':
			i++
		case quote != 0:
			quote = map[bool]byte{true: quote}[c != map[byte]byte{'"': '"', '$': '\''}[quote]]
		case c == '\'' && i > 0 && code[i-1] == '$':
			quote = '$' // $'...', where \ escapes as in "..."
		case c == '\'' || c == '"':
			quote = c
		case c == '<' && strings.HasPrefix(string(code[i:]), "<<") && !strings.HasPrefix(string(code[i:]), "<<<") && (i == 0 || code[i-1] != '<'):
			return "", fmt.Errorf("a here-document, which the scan cannot read")
		case c == '#' && (i == 0 || strings.IndexByte(" \t\n;&|()", code[i-1]) >= 0):
			for ; i+1 < len(code) && code[i+1] != '\n'; i++ {
				code[i] = ' '
			}
			code[i] = ' '
		}
	}
	return strings.ReplaceAll(string(code), "\\\n", " "), nil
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
