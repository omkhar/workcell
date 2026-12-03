// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"cmp"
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
	envDockerEnvRE  = regexp.MustCompile(`(?im)^[ \t]*ENV[ \t]+(.*)$`)
	envDockerEscRE  = regexp.MustCompile(`(?im)^[ \t]*#[ \t]*escape[ \t]*=`)
	envDockerCopyRE = regexp.MustCompile(`(?m)^COPY[ \t]+runtime/container/(\S+)[ \t]+/usr/local/libexec/workcell/(\S+)[ \t]*$`)
	envLauncherRE   = regexp.MustCompile(`(?m)(?:^|[ \t(])["']?(--env-file|--env|-e)["']?(?:(?:[ \t]|\\?\r?\n)+|=|)(["']?)(\$|[A-Za-z_][A-Za-z0-9_]*)?`)
	envShellLibRE   = regexp.MustCompile(`/usr/local/libexec/workcell/([A-Za-z0-9_.-]+\.sh)\b`)
	envRustEnvRE    = regexp.MustCompile(`(?:\bset_env_var|\bset_var|\.envs?|\bsetenv|\bputenv)\s*(?:::\s*<[^()]*>\s*)?\(\s*([^,)]*)`)
	// envRustSetterRE finds each mention of a function that sets an env name,
	// which must be a call (envRustCallRE), or a plain use of it, and of
	// Command::env, which a module path such as std::env::var also starts.
	envRustSetterRE = regexp.MustCompile(`\b(?:set_env_var|set_var|setenv|putenv)\b|::\s*(envs?)\b`)
	envRustCallRE   = regexp.MustCompile(`^(?:::\s*<[^()]*>\s*)?\(`)
	envRustExecRE   = regexp.MustCompile(`(?:^|[^\w"])(?:execve|execvpe|execle|fexecve|posix_spawnp?)\s*\(`)
	envDockerContRE = regexp.MustCompile(`\\[ \t\r]*\n(?:[ \t\r]*\n)*`)
	// envStartupFileRE finds a file that a shell or PAM reads into the env
	// of a session, which a RUN or a script could write names to.
	envStartupFileRE  = regexp.MustCompile(`/etc/(?:profile|environment|bash\.bashrc|bashrc|security/pam_env)|\.(?:bashrc|bash_profile|bash_login|profile|pam_environment)\b`)
	envRustTestsRE    = regexp.MustCompile(`(?m)^#\[cfg\(test\)\]\nmod [a-z_]+ \{\n`)
	envLauncherGlobs  = []string{"scripts/workcell", "scripts/lib/launcher/*.sh"}
	envRustLaunchGlob = []string{"runtime/container/rust/src/bin/*.rs", "runtime/container/rust/src/bin/common/*.rs"}
)

// EnvRuntimeNames returns the names that the runtime may set before the
// Gemini exec, as the repository sources show them: each ENV of the
// Dockerfile, each -e of the launcher, each name that the Rust provider
// launcher sets outside its test modules, and each variable that the
// entrypoint, the node wrapper that runs Gemini, the provider wrapper outside
// the pins of sanitize_gemini_sandbox_env, or a script that one runs or sources (as the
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
	scripts := []string{"runtime/container/entrypoint.sh", "runtime/container/provider-wrapper.sh", "runtime/container/bin/node"}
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
// outside set_env_var itself, as is an exec whose envp is not libc's environ.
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
	for _, at := range envRustExecRE.FindAllStringIndex(text, -1) {
		if args := envRustArgs(text[at[1]:]); len(args) == 0 || !slices.Contains([]string{"environ", "environ.cast()"}, args[len(args)-1]) {
			return fmt.Errorf("%s...) passes an env that the scan cannot read", strings.TrimLeft(text[at[0]:at[1]], " \t\n=(;{"))
		}
	}
	for _, at := range envRustSetterRE.FindAllStringSubmatchIndex(text, -1) {
		line := text[strings.LastIndexByte(text[:at[0]], '\n')+1:]
		line, _, _ = strings.Cut(line, "\n")
		rest := strings.TrimLeft(text[at[1]:], " \t\n")
		switch use := strings.HasPrefix(strings.TrimLeft(line, " \t"), "use ") || strings.HasPrefix(strings.TrimLeft(line, " \t"), "pub use "); {
		case strings.HasPrefix(strings.TrimLeft(line, " \t"), "//"), envRustCallRE.MatchString(rest), at[2] >= 0 && strings.HasPrefix(rest, "::"):
		case use && !regexp.MustCompile(`^as\b`).MatchString(rest):
		default:
			return fmt.Errorf("%s is not called by its name, so the scan cannot read what it sets", text[at[0]:at[1]])
		}
		if at[2] >= 0 && strings.HasPrefix(rest, "(") { // Command::env(&mut c, NAME, value)
			if args := envRustArgs(rest[1:]); len(args) < 2 || text[at[2]:at[3]] == "envs" || !envRustLiteralName(args[1], names) {
				return fmt.Errorf("%s(%s) names no fixed env name", text[at[0]:at[1]], strings.Join(args, ", "))
			}
		}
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

// envRustLiteralName adds the name that a string literal gives, if it does.
func envRustLiteralName(arg string, names map[string]bool) bool {
	name, ok := strings.CutPrefix(arg, `"`)
	if name, ok = strings.CutSuffix(name, `"`); ok && isEnvName(name) {
		names[name] = true
	}
	return ok && isEnvName(name)
}

// envRustArgs returns the arguments of the call whose text follows its open
// parenthesis, each trimmed, or none if the call does not end.
func envRustArgs(text string) []string {
	var args []string
	depth, start := 0, 0
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth < 0 {
				return append(args, strings.TrimSpace(text[start:i]))
			}
		case ',':
			if depth == 0 {
				args, start = append(args, strings.TrimSpace(text[start:i])), i+1
			}
		}
	}
	return nil
}

// envLauncherNames adds the name of each docker -e or --env of the launcher,
// whose value may follow on the next line. A -e at the start of a line or of
// an array, or after another option, is a docker one; one after a test word
// tests a file, and one after docker run, create or exec is a docker one too;
// one after another word may belong to that command, such as git cat-file -e. A name that is a variable, a docker -e or --env with no
// name, and --env-file are errors.
func envLauncherNames(text string, names map[string]bool) error {
	for _, at := range envLauncherRE.FindAllStringSubmatchIndex(text, -1) {
		prev := strings.TrimRight(text[strings.LastIndexByte(text[:at[2]], '\n')+1:at[2]], " \t\"'")
		if words := strings.FieldsFunc(prev, func(r rune) bool { return r == ' ' || r == '\t' || r == '(' }); len(words) > 0 && !strings.HasSuffix(prev, "(") {
			prev = words[len(words)-1]
		} else {
			prev = "-"
		}
		// A value on the next line, past no \, belongs to a -e only as a
		// docker option, and a -e) or -e | is a case pattern.
		docker := strings.HasPrefix(prev, "-") || slices.Contains([]string{"run", "create", "exec"}, prev)
		gap, after := strings.NewReplacer("\\\r\n", "", "\\\n", "").Replace(text[at[3]:at[4]]), strings.TrimLeft(text[at[3]:], "\"' \t")
		switch flag, quote, name := text[at[2]:at[3]], text[at[4]:at[5]], text[max(at[6], 0):max(at[7], 0)]; {
		case slices.Contains([]string{"[[", "[", "!", "||", "&&", "test"}, prev):
		case name == "" && after != "" && strings.ContainsAny(after[:1], ")|"):
		case strings.Contains(gap, "\n") && flag == "-e" && !docker:
		case flag == "--env-file" || (name == "$" && quote != "'" || name == "") && (flag == "--env" || docker):
			return fmt.Errorf("%s %s%s names no fixed env name", flag, quote, name)
		case isEnvName(name):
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
// drops comment lines before it joins continued lines, as Docker does, also
// past trailing blanks, a CRLF or empty lines, and refuses an escape
// directive, which changes the continuation, and a startup file of a shell.
func envDockerfileNames(dockerfile string, names map[string]bool) error {
	if envDockerEscRE.MatchString(dockerfile) {
		return fmt.Errorf("an escape directive changes the line continuation")
	} else if file := envStartupFileRE.FindString(dockerfile); file != "" {
		return fmt.Errorf("%s may set env names that the scan does not read", file)
	}
	var code strings.Builder
	for line := range strings.Lines(dockerfile) {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			code.WriteString(line)
		}
	}
	for _, m := range envDockerEnvRE.FindAllStringSubmatch(envDockerContRE.ReplaceAllString(code.String(), " "), -1) {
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
	envShellCommandRE = regexp.MustCompile("(?m)(?:^|[;&|(){!`]|\\b(?:then|do|else|while|until|if|elif|time|command|builtin)[ \\t])[ \\t]*(?:[A-Za-z_][A-Za-z0-9_]*=\\S*[ \\t]+)*(declare|typeset|local|export|readonly|read|mapfile|readarray|printf|getopts|wait|compgen|for|select|let|eval|coproc|source|\\.)(?:[ \\t]+|$)")
	envShellDynamicRE = regexp.MustCompile(`^\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?$`)
	// envShellAssignPrefixRE is NAME=, NAME+= or NAME[i]= at a command word.
	envShellParamRE        = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*|[0-9@*#?!$-])`)
	envShellAssignPrefixRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\[[^]\n]*\])?\+?=`)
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
	} else if word := envShellQuotedCommand(script); word != "" {
		return fmt.Errorf("%s quotes or escapes a command that may set a variable, which the scan does not read", word)
	} else if file := envStartupFileRE.FindString(script); file != "" {
		return fmt.Errorf("%s may set env names that the scan does not read", file)
	} else if word := envShellVarCommand(script); word != "" {
		return fmt.Errorf("%s runs a command that a variable names, which may set a variable that the scan does not read", word)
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
			if command == "printf" && len(words) > 0 && len(words[0]) > 2 && strings.HasPrefix(words[0], "-v") {
				words = []string{"-v", words[0][2:]} // printf -vNAME
			}
			if command == "printf" && (len(words) < 2 || words[0] != "-v") || command == "getopts" && len(words) < 2 {
				continue
			}
			words = words[1:2]
		}
		// argOptions take the rest of their word or the next word as a value,
		// as getopts reads them; the value of read -a, wait -p or compgen -V
		// is a name, and only it is for wait and compgen.
		argOptions := map[string]string{"read": "dinNptua", "mapfile": "dnOsuCc", "readarray": "dnOsuCc", "wait": "p", "compgen": "AGWFCXPSoV"}[command]
		nameOption := map[string]byte{"wait": 'p', "compgen": 'V'}[command]
		var targets []string
		for i := 0; i < len(words); i++ {
			if word := words[i]; len(word) < 2 || !strings.ContainsAny(word[:1], "-+") {
				if nameOption == 0 {
					targets = append(targets, word)
				}
			} else if slices.Contains([]string{"declare", "typeset", "export", "readonly"}, command) && strings.Contains(word, "f") {
				return fmt.Errorf("%s %s names a function, which a child may take as a BASH_FUNC_ env name", command, word)
			} else if slices.Contains([]string{"declare", "typeset", "local"}, command) && strings.Contains(word, "n") {
				return fmt.Errorf("%s %s makes a nameref", command, word)
			} else if at := strings.IndexAny(word[1:], argOptions) + 1; at > 0 {
				value := word[at+1:]
				if value == "" && i+1 < len(words) {
					i++
					value = words[i]
				}
				if word[at] == cmp.Or(nameOption, 'a') {
					targets = append(targets, value)
				}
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

// envShellCommandWords are the commands that envShellCommandRE reads, and
// the command and builtin that may come before one.
const envShellCommandWords = " declare typeset local export readonly read mapfile readarray printf getopts wait compgen for select let eval coproc source . command builtin "

// envShellQuotedCommand returns the first word of code that quotes or escapes
// one of envShellCommandWords and has an argument after it, as in "export" X
// or \export X, which bash runs as that command. It reads quotes as
// envShellCode does, so it may refuse such a word in a string too.
func envShellQuotedCommand(code string) string {
	var plain strings.Builder
	start, quote, quoted := -1, byte(0), false
	for i := 0; i <= len(code); i++ {
		c := byte(' ') // the end of code ends its last word
		if i < len(code) {
			c = code[i]
		}
		if start < 0 && strings.IndexByte(" \t\n;&|()<>`", c) < 0 {
			start = i
		}
		switch {
		case quote == '\'' && c == '\'', quote == '"' && c == '"':
			quote = 0
		case quote == '\'':
			plain.WriteByte(c)
		case c == '\\' && i+1 < len(code):
			i, quoted = i+1, true
			plain.WriteByte(code[i])
		case quote == '"':
			plain.WriteByte(c)
		case c == '$' && i+1 < len(code) && (code[i+1] == '\'' || code[i+1] == '"'):
			i, quote, quoted = i+1, code[i+1], true // $'...' or $"..."
		case c == '\'' || c == '"':
			quote, quoted = c, true
		case strings.IndexByte(" \t\n;&|()<>`", c) >= 0:
			if quoted && strings.Contains(envShellCommandWords, " "+plain.String()+" ") && envShellArgued(code[i:]) {
				return code[start:i]
			}
			start, quoted = -1, false
			plain.Reset()
		default:
			plain.WriteByte(c)
		}
	}
	return ""
}

// envShellArgued reports whether a word starts the text after the end of a
// command word, on the same command.
func envShellArgued(rest string) bool {
	rest = strings.TrimLeft(rest, " \t")
	return rest != "" && strings.IndexByte("\n;&|)<>`", rest[0]) < 0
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

// envShellVarCommand returns the first command word of code that an
// expansion gives, as in $p -v NAME, unless it is a variable that the script
// sets only to an absolute path, or "$@" that runs in the background.
func envShellVarCommand(code string) string {
	for _, start := range envShellCommandStarts(code) {
		word := code[start:]
		word = word[:max(0, strings.IndexAny(word+"\n", " \t\n;&|<>"))]
		m := envShellDynamicRE.FindStringSubmatch(strings.Trim(word, `"`))
		if !strings.HasPrefix(strings.TrimPrefix(word, `"`), "$") {
			continue
		} else if line, _, _ := strings.Cut(code[start:], "\n"); strings.Trim(word, `"`) == "$@" && strings.HasSuffix(strings.TrimSpace(line), "&") && !strings.HasSuffix(strings.TrimSpace(line), "&&") {
			continue
		} else if m == nil || !envShellPathVariable(code, m[1]) {
			return word
		}
	}
	return ""
}

// envShellPathVariable reports whether code assigns name, and only an
// absolute path with no expansion in it.
func envShellPathVariable(code, name string) bool {
	set := false
	for _, at := range envShellAssignRE.FindAllStringSubmatchIndex(code, -1) {
		if code[at[2]:at[3]] != name {
			continue
		}
		value := code[at[1]:]
		value = strings.Trim(value[:max(0, strings.IndexAny(value+"\n", " \t\n;&|)"))], `"'`)
		if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "$`") {
			return false
		}
		set = true
	}
	return set
}

// envShellCommandStarts returns the offset of each command word of code,
// past assignments and reserved words, outside a [[ ]] test, an arithmetic
// expression, an array literal, ${ } and the patterns of a case, in $( ) and
// ` ` too. It reads code as envShellCode leaves it: comments blank and no
// continued lines.
func envShellCommandStarts(code string) []int {
	var starts []int
	// Frames: 'c' commands, 'b' ` `, 'k' case patterns, 'C' the commands of
	// one, 'q' " ", 't' [[ ]], 'm' (( )), 'n' ( ) in it, 'a' =( ), 'p' ${ }.
	stack, expect, value, inCase := []byte{'c'}, true, 0, false
	push := func(frame byte) { stack = append(stack, frame) }
	pop := func() {
		if len(stack) > 1 {
			stack = stack[:len(stack)-1]
		}
	}
	for i := 0; i < len(code); i++ {
		c, top, next := code[i], stack[len(stack)-1], code[min(i+1, len(code)-1)]
		if i+1 == len(code) {
			next = 0
		}
		if value == len(stack) && strings.IndexByte(" \t\n;&|)", c) >= 0 {
			value = 0 // the value of an assignment ends
		}
		commands := top == 'c' || top == 'b' || top == 'C'
		end := i + strings.IndexAny(code[i:]+" ", " \t\n;&|()<>\"'`$\\")
		switch word := expect && value != len(stack) && commands; {
		case c == '\\':
			i++
			expect = false
		case top == 'm' && c == ')' && next == ')':
			pop()
			i++
		case (top == 'm' || top == 'n') && c == '(':
			push('n')
		case top == 'n' && c == ')', top == 'p' && c == '}', top == 'a' && c == ')', top == 'q' && c == '"', top == 'b' && c == '`':
			pop()
			expect = expect && top == 'b'
		case top == 't' && c == ']' && next == ']' && strings.IndexByte(" \t", code[i-1]) >= 0 && strings.IndexByte(" \t\n;&|)", (code + " ")[i+2]) >= 0:
			pop()
			i++
		case top == 'k' && c == ')':
			push('C')
			expect = true
		case top == 'k' && code[i:end] == "esac", top == 'C' && word && code[i:end] == "esac":
			stack = stack[:len(stack)-map[bool]int{true: 2, false: 1}[top == 'C']]
			i, expect = end-1, false
		case top == 'C' && c == ';' && (next == ';' || next == '&'):
			pop()
			i++
		case c == '$' && strings.HasPrefix(code[i+1:], "(("):
			push('m')
			i += 2
		case c == '$' && (next == '(' || next == '{'):
			if word {
				starts = append(starts, i)
			}
			push(map[byte]byte{'(': 'c', '{': 'p'}[next])
			expect = next == '('
			i++
		case c == '$' && top != 'q':
			if word {
				starts = append(starts, i)
			}
			if name := envShellParamRE.FindString(code[i+1:]); name != "" {
				i += len(name)
			}
			expect = false
		case c == '`':
			push('b')
			expect = true
		case c == '"' && top != 'q':
			if word {
				starts = append(starts, i)
				expect = false
			}
			push('q')
		case !commands:
		case c == '\'':
			quote := strings.IndexByte(code[i+1:], '\'')
			if quote < 0 {
				return starts
			}
			i, expect = i+quote+1, false
		case strings.IndexByte(" \t", c) >= 0, c == '&' && (next == '>' || i > 0 && strings.IndexByte("<>", code[i-1]) >= 0):
		case strings.IndexByte("\n;&|!{", c) >= 0:
			expect = true
		case c == '(' && next == '(':
			push('m')
			i++
		case c == '(':
			push('c')
			expect = true
		case c == ')':
			pop()
			expect = false
		case c == '[' && next == '[' && expect:
			push('t')
			i++
			expect = false
		case value == len(stack):
		case inCase && code[i:end] == "in":
			push('k')
			i, inCase = end-1, false
		default:
			if assign := envShellAssignPrefixRE.FindString(code[i:]); assign != "" && expect {
				i += len(assign) - 1
				if strings.HasPrefix(code[i+1:], "(") {
					push('a')
					i++
				} else {
					value = len(stack) // the command, if any, comes after its value
				}
				continue
			} else if strings.HasSuffix(code[i:end], "=") && strings.HasPrefix(code[end:], "(") {
				push('a') // an array value of declare -a NAME=( )
				i = end
				continue
			} else if word && !slices.Contains([]string{"then", "do", "else", "elif", "if", "while", "until", "time", "command", "builtin", "}"}, code[i:end]) {
				starts = append(starts, i)
				inCase, expect = code[i:end] == "case", false
			}
			i = max(i, end-1)
		}
	}
	return starts
}
