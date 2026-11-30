// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

// ValidateContainerSmokeBuildEpoch requires scripts/container-smoke.sh to run
// the fixed default epoch assignment once. A per-commit epoch reaches every
// runtime-image RUN layer and defeats the BuildKit cache. A bare assignment is
// a command with no name, so the shared shell-invocation parser sees it with no
// arguments; a comment, a heredoc body, a quoted decoy or an assignment that
// prefixes another command does not count.
func ValidateContainerSmokeBuildEpoch(script string) error {
	count := 0
	for _, invocation := range ShellInvocations(script, `SOURCE_DATE_EPOCH=${SOURCE_DATE_EPOCH:-0}`) {
		if len(invocation.Args) == 0 {
			count++
		}
	}
	if count != 1 {
		return errors.New("Expected the smoke build epoch to default to a fixed value, not the HEAD commit time")
	}
	return nil
}

// optionValues returns, in order, each value buildx reads for one option
// spelled -s X, --long X, --long=X, -sX or -s=X.
func optionValues(args []string, short, long string) []string {
	var values []string
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == short || arg == long:
			if i+1 < len(args) {
				i++
				values = append(values, args[i])
			}
		case strings.HasPrefix(arg, long+"="):
			values = append(values, strings.TrimPrefix(arg, long+"="))
		case strings.HasPrefix(arg, short) && !strings.HasPrefix(arg, "--"):
			values = append(values, strings.TrimPrefix(arg[len(short):], "="))
		}
	}
	return values
}

// smokeImageTagDefaultRE reads the literal default tag that IMAGE_TAG takes.
var smokeImageTagDefaultRE = regexp.MustCompile(`IMAGE_TAG="?\$\{WORKCELL_IMAGE_TAG:-([^}"]+)\}`)

// canonicalImageRef applies Docker's reference defaults: registry docker.io,
// namespace library for a single-segment name, and tag latest.
func canonicalImageRef(ref string) string {
	ref = strings.TrimPrefix(strings.TrimPrefix(ref, "index.docker.io/"), "docker.io/")
	if name := strings.TrimPrefix(ref, "library/"); !strings.Contains(name, "/") {
		ref = name
	}
	if !strings.ContainsAny(ref[strings.LastIndex(ref, "/")+1:], ":@") {
		ref += ":latest"
	}
	return ref
}

func ValidateContainerSmokeFlagInventory(script string) error {
	var defaults []string
	for _, match := range smokeImageTagDefaultRE.FindAllStringSubmatch(script, -1) {
		defaults = append(defaults, canonicalImageRef(match[1]))
	}
	inventoryErr := errors.New("Expected the smoke lane to run the flag inventory once against the built image tag after the image build")
	// Every buildx_cmd call counts, also behind NAME=value words, whose first
	// word the reader is asked for. ponytail: fold into PR 803's shared rule.
	names := []string{"buildx_cmd"}
	for line := range strings.Lines(strings.ReplaceAll(script, "\\\n", "")) {
		words, _, _, _, _, _ := shellWords(strings.TrimSuffix(line, "\n"), nil)
		for _, each := range splitCommands(words) {
			args := texts(each.args)
			if run := assignmentRun(args); run > 0 && run < len(args) && args[run] == "buildx_cmd" {
				if strings.ContainsAny(args[0], " \t\n") {
					return inventoryErr // the reader cannot match a word with blanks
				}
				names = append(names, args[0])
			}
		}
	}
	slices.Sort(names)
	var builds []Invocation
	foreign := map[int]bool{} // a build under another prefix replaces the image but cannot comply
	for _, name := range slices.Compact(names) {
		for _, invocation := range ShellInvocations(script, name) {
			if name == "buildx_cmd" {
				builds = append(builds, invocation)
			} else if run := assignmentRun(invocation.Args); run < len(invocation.Args) && invocation.Args[run] == "buildx_cmd" {
				builds = append(builds, Invocation{invocation.Args[run+1:], invocation.Position})
				foreign[invocation.Position] = run > 0 || name != "SOURCE_DATE_EPOCH=${BUILD_SOURCE_DATE_EPOCH}"
			}
		}
	}
	slices.SortFunc(builds, func(a, b Invocation) int { return a.Position - b.Position })
	build := -1
	for _, invocation := range builds {
		// NUL-joined argv makes each check exact: a word cannot contain NUL, and
		// the last --load spelling wins, so a later --load=false is not a load.
		args := "\x00" + strings.Join(invocation.Args, "\x00") + "\x00"
		// The last -f wins; every -t tags the image. The last build that names
		// IMAGE_TAG or its literal default decides the image, so a later
		// retagging build must itself comply.
		files := optionValues(invocation.Args, "-f", "--file")
		tags := optionValues(invocation.Args, "-t", "--tag")
		if !strings.Contains(args, "IMAGE_TAG") && !slices.ContainsFunc(tags, func(tag string) bool { return slices.Contains(defaults, canonicalImageRef(tag)) }) {
			continue
		}
		build = -1
		if !foreign[invocation.Position] && len(files) > 0 && files[len(files)-1] == "${ROOT_DIR}/runtime/container/Dockerfile" && (slices.Contains(tags, "${IMAGE_TAG}") || slices.Contains(tags, "$IMAGE_TAG")) && strings.LastIndex(args, "\x00--load\x00") > strings.LastIndex(args, "\x00--load=") {
			build = invocation.Position
		}
	}
	// The flag inventory and the env inventory of the Gemini bundle each run
	// once against the built image.
	for _, check := range []struct {
		script string
		err    error
	}{
		{"check-flag-inventory.sh", inventoryErr},
		{"check-env-inventory.sh", errors.New("Expected the smoke lane to run the env inventory once against the built image tag after the image build")},
	} {
		checks := 0
		for _, invocation := range ShellInvocations(script, "WORKCELL_GO_BIN=${GO_BIN} WORKCELL_IMAGE_TAG=${IMAGE_TAG} WORKCELL_CONTAINER_SMOKE_DOCKER_CONTEXT=${DOCKER_CONTEXT_NAME} ${ROOT_DIR}/scripts/"+check.script) {
			if len(invocation.Args) == 0 && build >= 0 && invocation.Position > build {
				checks++
			}
		}
		if checks != 1 {
			return check.err
		}
	}
	return nil
}

// assignmentRun counts the leading words with "=", which bash reads as assignments.
func assignmentRun(args []string) int {
	run := 0
	for run < len(args) && strings.Contains(args[run], "=") {
		run++
	}
	return run
}
