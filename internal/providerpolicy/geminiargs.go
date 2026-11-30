// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package providerpolicy

import "strings"

// geminiYargsArg returns a long argument in the form that yargs-parser 21
// reads it, so that the Gemini policy compares that form:
//   - camel-case expansion drops each _ of a dashed name, as each - (--yolo_-
//     sets yolo), so the name loses its _;
//   - a one-letter name is its short alias (--y, --y=true and --y.x set
//     yolo), so the argument becomes that short option;
//   - --NAME.SUB sets the key NAME (dot notation), and --no-NAME.SUB makes NAME
//     an object, which is truthy, so the argument becomes --NAME=.
func geminiYargsArg(arg string) string {
	name, value, attached := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	if !strings.HasPrefix(arg, "--") || name == "" {
		return arg
	}
	underscored := strings.Contains(name, "_")
	name, _, dotted := strings.Cut(strings.ReplaceAll(name, "_", ""), ".")
	if dotted && strings.HasPrefix(asciiLower(name), "no-") {
		name = name[len("no-"):]
	}
	switch {
	case len(strings.ReplaceAll(name, "-", "")) == 1:
		return "-" + strings.ReplaceAll(name, "-", "")
	case dotted:
		return "--" + name + "="
	case underscored && attached:
		return "--" + name + "=" + value
	case underscored:
		return "--" + name
	}
	return arg
}
