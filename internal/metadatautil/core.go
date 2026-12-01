// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/providerid"

	"github.com/omkhar/workcell/internal/rootio"
)

var hexDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

const missingTrackedInputMsg = "tracked release input is missing from the working tree; stage the deletion or restore the file before generating a verified build input manifest: %s"

// HadolintChecksumManifestMaxBytes bounds release-manifest input accepted by
// the updater parser.
const HadolintChecksumManifestMaxBytes = 64 * 1024

type ControlPlaneArtifact struct {
	Kind        string
	RepoPath    string
	RuntimePath string
}

func readText(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

func readJSONFile(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(content, target)
}

func writeJSONFile(path string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	content = append(content, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content, 0o644)
}

func sha256HexFile(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), nil
}

func isHexDigest(value string) bool {
	return hexDigestPattern.MatchString(value)
}

func resolveRepoRootFromDockerfile(dockerfilePath string) string {
	return filepath.Clean(filepath.Join(filepath.Dir(dockerfilePath), "..", ".."))
}

func ensureRegularFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("control-plane artifact must be a regular file: %s", path)
	}
	return nil
}

func ensureNoSymlinkRelativePath(rootDir, relativePath, label string) error {
	parts := strings.Split(filepath.Clean(relativePath), string(filepath.Separator))
	current := rootDir
	for _, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s must not be a symlink: %s", label, relativePath)
		}
	}
	return nil
}

func ensureTrackedRegularFile(rootDir, repoPath string) error {
	path := filepath.Join(rootDir, repoPath)
	if err := ensureNoSymlinkRelativePath(rootDir, repoPath, "control-plane artifact"); err != nil {
		return err
	}
	if err := ensureRegularFile(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("missing control-plane artifact: %s", repoPath)
		}
		return fmt.Errorf("checking control-plane artifact %s: %w", repoPath, err)
	}
	return nil
}

func gitOutput(rootDir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", rootDir}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

func gitInsideWorkTree(rootDir string) bool {
	output, err := gitOutput(rootDir, "rev-parse", "--is-inside-work-tree")
	if err != nil {
		return false
	}
	return strings.TrimSpace(output) == "true"
}

func gitTopLevel(rootDir string) (string, error) {
	output, err := gitOutput(rootDir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return filepath.Clean(strings.TrimSpace(output)), nil
}

// gitRootMatches reports whether git operations should run against rootDir,
// i.e. rootDir is inside a work tree and is itself that work tree's top level.
func gitRootMatches(rootDir string) bool {
	if !gitInsideWorkTree(rootDir) {
		return false
	}
	topLevel, err := gitTopLevel(rootDir)
	if err != nil {
		return false
	}
	return filepath.Clean(topLevel) == filepath.Clean(rootDir)
}

// maxGitIndexBytes bounds the index snapshot that gitLsFiles reads.
const maxGitIndexBytes = 256 << 20

// gitLsFiles runs git ls-files on a private copy of the index of rootDir. Git
// reads a missing index as an empty one, so git ls-files would succeed with no
// paths when another process replaces the index during the read, and every
// tracked input would look untracked (#880). The copy is read once, so a
// missing index stops here, and git reads exactly the bytes that were read.
func gitLsFiles(rootDir string, args ...string) (string, error) {
	indexPath, err := gitOutput(rootDir, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return "", err
	}
	data, err := rootio.ReadFileNoFollow(strings.TrimSpace(indexPath), "git index", maxGitIndexBytes)
	if err != nil {
		return "", fmt.Errorf("git index for %s is unreadable, so the tracked file list cannot be trusted: %w", rootDir, err)
	}
	snapshot, err := os.CreateTemp("", "workcell-git-index-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(snapshot.Name())
	if _, err := snapshot.Write(data); err != nil {
		snapshot.Close()
		return "", err
	}
	if err := snapshot.Close(); err != nil {
		return "", err
	}
	cmd := exec.Command("git", append([]string{"-C", rootDir, "ls-files"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_INDEX_FILE="+snapshot.Name(), "GIT_OPTIONAL_LOCKS=0")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(output), nil
}

func gitTrackedFiles(rootDir string) ([]string, bool, error) {
	if !gitRootMatches(rootDir) {
		return nil, false, nil
	}

	output, err := gitLsFiles(rootDir, "-z", "--cached", "--modified", "--deduplicate")
	if err != nil {
		return nil, false, err
	}
	parts := strings.Split(output, "\x00")
	tracked := make([]string, 0, len(parts))
	for _, path := range parts {
		if path == "" {
			continue
		}
		if err := ensureNoSymlinkRelativePath(rootDir, path, "tracked release input"); err != nil {
			return nil, true, err
		}
		info, err := os.Lstat(filepath.Join(rootDir, path))
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if path != "" {
			tracked = append(tracked, path)
		}
	}
	slices.Sort(tracked)
	return tracked, true, nil
}

func gitTrackedSubset(rootDir string, paths []string, requireTracked bool) ([]string, error) {
	unique := make([]string, 0, len(paths))
	seen := map[string]struct{}{}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if _, ok := seen[path]; ok {
			continue
		}
		seen[path] = struct{}{}
		unique = append(unique, path)
	}
	slices.Sort(unique)

	if !gitRootMatches(rootDir) {
		return unique, nil
	}

	args := append([]string{"--"}, unique...)
	output, err := gitLsFiles(rootDir, args...)
	if err != nil {
		return nil, err
	}
	tracked := map[string]struct{}{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line != "" {
			tracked[line] = struct{}{}
		}
	}
	omitted := make([]string, 0)
	rendered := make([]string, 0, len(unique))
	for _, path := range unique {
		if _, ok := tracked[path]; ok {
			rendered = append(rendered, path)
			continue
		}
		omitted = append(omitted, path)
	}
	if requireTracked && len(omitted) > 0 {
		var builder strings.Builder
		builder.WriteString("Release-critical inputs must be tracked before generating a verified build input manifest:\n")
		for _, path := range omitted {
			builder.WriteString("  - ")
			builder.WriteString(path)
			builder.WriteByte('\n')
		}
		return nil, errors.New(strings.TrimSuffix(builder.String(), "\n"))
	}
	return rendered, nil
}

func walkFiles(rootDir, relativeRoot string, excludeParts ...string) ([]string, error) {
	base := filepath.Join(rootDir, relativeRoot)
	excluded := map[string]struct{}{}
	for _, part := range excludeParts {
		excluded[part] = struct{}{}
	}

	paths := make([]string, 0)
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		for _, part := range parts {
			if _, ok := excluded[part]; ok {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		isRegular, err := dirEntryIsRegular(d)
		if err != nil {
			return err
		}
		if isRegular {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	return paths, nil
}

func walkRepoFiles(rootDir string) ([]string, error) {
	excluded := map[string]struct{}{
		".git":         {},
		"dist":         {},
		"tmp":          {},
		"node_modules": {},
		"target":       {},
	}
	paths := make([]string, 0)
	err := filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		for _, part := range parts {
			if _, ok := excluded[part]; ok {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if strings.Contains(rel, "__pycache__") || strings.HasSuffix(rel, ".pyc") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		isRegular, err := dirEntryIsRegular(d)
		if err != nil {
			return err
		}
		if isRegular {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	return paths, nil
}

func dirEntryIsRegular(d fs.DirEntry) (bool, error) {
	mode := d.Type()
	if mode.IsRegular() {
		return true, nil
	}
	if mode&fs.ModeType != 0 {
		return false, nil
	}
	info, err := d.Info()
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func digestMap(rootDir string, paths []string) (map[string]string, error) {
	result := make(map[string]string, len(paths))
	for _, relativePath := range paths {
		candidate := filepath.Join(rootDir, relativePath)
		if err := ensureNoSymlinkRelativePath(rootDir, relativePath, "tracked release input"); err != nil {
			return nil, err
		}
		info, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf(missingTrackedInputMsg, relativePath)
			}
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf(missingTrackedInputMsg, relativePath)
		}
		sum, err := sha256HexFile(candidate)
		if err != nil {
			return nil, err
		}
		result[relativePath] = sum
	}
	return result, nil
}

func ExtractDockerfileArg(dockerfilePath, argName string) (string, error) {
	text, err := readText(dockerfilePath)
	if err != nil {
		return "", err
	}
	pattern := regexp.MustCompile(`(?m)^ARG ` + regexp.QuoteMeta(argName) + `=(.+)$`)
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return "", fmt.Errorf("unable to extract %s from %s", argName, dockerfilePath)
	}
	return strings.TrimSpace(match[1]), nil
}

func ExtractClaudeSHA(dockerfilePath, targetArch string) (string, error) {
	text, err := readText(dockerfilePath)
	if err != nil {
		return "", err
	}
	pattern := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(targetArch) + `\)\s+\\\s*CLAUDE_PLATFORM="[^"]+";\s+\\\s*CLAUDE_SHA256="([0-9a-f]{64})";`)
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return "", fmt.Errorf("unable to extract CLAUDE_SHA256 for %s", targetArch)
	}
	return match[1], nil
}

func ExtractCodexSHA(dockerfilePath, targetArch string) (string, error) {
	return extractCodexChecksum(dockerfilePath, targetArch, "CODEX_SHA256")
}

func ExtractCodexCodeModeHostSHA(dockerfilePath, targetArch string) (string, error) {
	return extractCodexChecksum(dockerfilePath, targetArch, "CODEX_CODE_MODE_HOST_SHA256")
}

func extractCodexChecksum(dockerfilePath, targetArch, variable string) (string, error) {
	text, err := readText(dockerfilePath)
	if err != nil {
		return "", err
	}
	pattern := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(targetArch) + `\)\s+\\(?:\s*CODEX_[A-Z0-9_]+="[^"]+";\s+\\)*\s*` + regexp.QuoteMeta(variable) + `="([0-9a-f]{64})";`)
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return "", fmt.Errorf("unable to extract %s for %s", variable, targetArch)
	}
	return match[1], nil
}

func codexBuildInputAssets(dockerfilePath, codexVersion string) (map[string]any, error) {
	assets := map[string]any{}
	for _, target := range []struct {
		arch string
		name string
	}{
		{arch: "arm64", name: "aarch64-unknown-linux-musl"},
		{arch: "amd64", name: "x86_64-unknown-linux-musl"},
	} {
		sha, err := ExtractCodexSHA(dockerfilePath, target.arch)
		if err != nil {
			return nil, err
		}
		codeModeHostSHA, err := ExtractCodexCodeModeHostSHA(dockerfilePath, target.arch)
		if err != nil {
			return nil, err
		}
		assetRoot := "https://github.com/openai/codex/releases/download/rust-v" + codexVersion
		assets[target.arch] = map[string]any{
			"arch":                  target.name,
			"sha256":                sha,
			"url":                   assetRoot + "/codex-" + target.name + ".tar.gz",
			"code_mode_host_sha256": codeModeHostSHA,
			"code_mode_host_url":    assetRoot + "/codex-code-mode-host-" + target.name + ".tar.gz",
		}
	}
	return assets, nil
}

func ExtractCopilotSHA(dockerfilePath, targetArch string) (string, error) {
	text, err := readText(dockerfilePath)
	if err != nil {
		return "", err
	}
	pattern := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(targetArch) + `\)\s+\\\s*COPILOT_PLATFORM="[^"]+";\s+\\\s*COPILOT_SHA256="([0-9a-f]{64})";`)
	match := pattern.FindStringSubmatch(text)
	if match == nil {
		return "", fmt.Errorf("unable to extract COPILOT_SHA256 for %s", targetArch)
	}
	return match[1], nil
}

func HadolintManifestChecksum(manifest []byte, assetName string) (string, error) {
	invalidManifest := func() error {
		return fmt.Errorf("Hadolint checksum manifest must contain exactly one 64-hex digest for %s", assetName)
	}
	if len(manifest) > HadolintChecksumManifestMaxBytes || assetName == "" || strings.ContainsAny(assetName, "*\t\r\n ") {
		return "", invalidManifest()
	}

	candidates := 0
	digest := ""
	for line := range strings.SplitSeq(string(manifest), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[1] != assetName && fields[1] != "*"+assetName) {
			continue
		}
		candidates++
		normalizedDigest := strings.ToLower(fields[0])
		if len(fields) != 2 || fields[1] != "*"+assetName || !hexDigestPattern.MatchString(normalizedDigest) {
			return "", invalidManifest()
		}
		digest = normalizedDigest
	}
	if candidates != 1 {
		return "", invalidManifest()
	}
	return digest, nil
}

func ManifestChecksum(manifestPath, platform string) (string, error) {
	var manifest map[string]any
	if err := readJSONFile(manifestPath, &manifest); err != nil {
		return "", err
	}
	platforms, ok := manifest["platforms"].(map[string]any)
	if !ok {
		return "", fmt.Errorf("missing checksum for %s in Claude release manifest", platform)
	}
	entry, ok := platforms[platform].(map[string]any)
	if !ok {
		return "", fmt.Errorf("missing checksum for %s in Claude release manifest", platform)
	}
	checksum, ok := entry["checksum"].(string)
	if !ok || checksum == "" {
		return "", fmt.Errorf("missing checksum for %s in Claude release manifest", platform)
	}
	return checksum, nil
}

func ManifestVersion(manifestPath, expectedVersion string) error {
	var manifest map[string]any
	if err := readJSONFile(manifestPath, &manifest); err != nil {
		return err
	}
	version, _ := manifest["version"].(string)
	if version != expectedVersion {
		return fmt.Errorf(
			"claude release manifest version %q does not match pinned %q",
			version,
			expectedVersion,
		)
	}
	return nil
}

func GenerateControlPlaneManifest(rootDir, outputPath string) error {
	hostArtifacts := []string{
		"scripts/workcell",
		"scripts/check-publish-commit-signatures.sh",
		"scripts/lib/extract_direct_mounts",
		"scripts/lib/launcher/host-detect.sh",
		"scripts/lib/launcher/host-exec.sh",
		"scripts/lib/launcher/go-hostutil.sh",
		"scripts/lib/launcher/egress-endpoints.sh",
		"scripts/lib/launcher/generated-adapters.sh",
		"scripts/lib/render_injection_bundle",
		"scripts/lib/sessionctl-shim.sh",
		"scripts/lib/shellproto.sh",
		"scripts/lib/trusted-docker-client.sh",
	}
	runtimeArtifacts := []ControlPlaneArtifact{
		{Kind: "adapter-baseline", RepoPath: "adapters/claude/.claude/settings.json", RuntimePath: "/opt/workcell/adapters/claude/.claude/settings.json"},
		{Kind: "adapter-baseline", RepoPath: "adapters/claude/CLAUDE.md", RuntimePath: "/opt/workcell/adapters/claude/CLAUDE.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/claude/hooks/guard-bash.sh", RuntimePath: "/opt/workcell/adapters/claude/hooks/guard-bash.sh"},
		{Kind: "adapter-baseline", RepoPath: "adapters/claude/managed-settings.json", RuntimePath: "/opt/workcell/adapters/claude/managed-settings.json"},
		{Kind: "adapter-baseline", RepoPath: "adapters/claude/mcp-template.json", RuntimePath: "/opt/workcell/adapters/claude/mcp-template.json"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/AGENTS.md", RuntimePath: "/opt/workcell/adapters/codex/.codex/AGENTS.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/agents/anthropic_claude_compat.md", RuntimePath: "/opt/workcell/adapters/codex/.codex/agents/anthropic_claude_compat.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/agents/apple_platform_boundary.md", RuntimePath: "/opt/workcell/adapters/codex/.codex/agents/apple_platform_boundary.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/agents/distinguished_security.md", RuntimePath: "/opt/workcell/adapters/codex/.codex/agents/distinguished_security.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/agents/openai_codex_platform.md", RuntimePath: "/opt/workcell/adapters/codex/.codex/agents/openai_codex_platform.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/breakglass.config.toml", RuntimePath: "/opt/workcell/adapters/codex/.codex/breakglass.config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/build.config.toml", RuntimePath: "/opt/workcell/adapters/codex/.codex/build.config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/config.toml", RuntimePath: "/opt/workcell/adapters/codex/.codex/config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/development.config.toml", RuntimePath: "/opt/workcell/adapters/codex/.codex/development.config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/rules/default.rules", RuntimePath: "/opt/workcell/adapters/codex/.codex/rules/default.rules"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/.codex/strict.config.toml", RuntimePath: "/opt/workcell/adapters/codex/.codex/strict.config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/managed_config.toml", RuntimePath: "/opt/workcell/adapters/codex/managed_config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/mcp/config.toml", RuntimePath: "/opt/workcell/adapters/codex/mcp/config.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/codex/requirements.toml", RuntimePath: "/opt/workcell/adapters/codex/requirements.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/copilot/README.md", RuntimePath: "/opt/workcell/adapters/copilot/README.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/gemini/.gemini/settings.json", RuntimePath: "/opt/workcell/adapters/gemini/.gemini/settings.json"},
		{Kind: "adapter-baseline", RepoPath: "adapters/gemini/GEMINI.md", RuntimePath: "/opt/workcell/adapters/gemini/GEMINI.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/gemini/system-settings.json", RuntimePath: "/opt/workcell/adapters/gemini/system-settings.json"},
		{Kind: "adapter-baseline", RepoPath: "adapters/gemini/admin-policy.toml", RuntimePath: "/opt/workcell/adapters/gemini/admin-policy.toml"},
		{Kind: "adapter-baseline", RepoPath: "adapters/opencode/README.md", RuntimePath: "/opt/workcell/adapters/opencode/README.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/amp/README.md", RuntimePath: "/opt/workcell/adapters/amp/README.md"},
		{Kind: "adapter-baseline", RepoPath: "adapters/goose/README.md", RuntimePath: "/opt/workcell/adapters/goose/README.md"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/assurance.sh", RuntimePath: "/usr/local/libexec/workcell/assurance.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/bin/apt-helper.sh", RuntimePath: "/usr/local/libexec/workcell/apt-helper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/bin/apt-wrapper.sh", RuntimePath: "/usr/local/libexec/workcell/apt-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/bin/sudo-wrapper.sh", RuntimePath: "/usr/local/libexec/workcell/sudo-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/detached-stdin-wrapper.sh", RuntimePath: "/usr/local/libexec/workcell/detached-stdin-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/development-wrapper.sh", RuntimePath: "/usr/local/libexec/workcell/development-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/entrypoint.sh", RuntimePath: "/usr/local/libexec/workcell/entrypoint.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/generated-adapters.sh", RuntimePath: "/usr/local/libexec/workcell/generated-adapters.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/bin/git", RuntimePath: "/usr/local/libexec/workcell/git-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/home-control-plane.sh", RuntimePath: "/usr/local/libexec/workcell/home-control-plane.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/bin/node", RuntimePath: "/usr/local/libexec/workcell/node-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/provider-wrapper.sh", RuntimePath: "/usr/local/libexec/workcell/provider-wrapper.sh"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/gemini-env-guard.mjs", RuntimePath: "/usr/local/libexec/workcell/gemini-env-guard.mjs"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/public-node-guard.mjs", RuntimePath: "/usr/local/libexec/workcell/public-node-guard.mjs"},
		{Kind: "runtime-control-plane", RepoPath: "runtime/container/runtime-user.sh", RuntimePath: "/usr/local/libexec/workcell/runtime-user.sh"},
		{Kind: "runtime-control-plane", RepoPath: "adapters/claude/managed-settings.json", RuntimePath: "/etc/claude-code/managed-settings.json"},
		{Kind: "runtime-control-plane", RepoPath: "adapters/codex/requirements.toml", RuntimePath: "/etc/codex/requirements.toml"},
		{Kind: "runtime-control-plane", RepoPath: "adapters/gemini/system-settings.json", RuntimePath: "/etc/gemini-cli/settings.json"},
		{Kind: "runtime-control-plane", RepoPath: "adapters/gemini/admin-policy.toml", RuntimePath: "/etc/gemini-cli/policies/workcell.toml"},
	}

	renderedHost := make([]map[string]any, 0, len(hostArtifacts))
	for _, repoPath := range hostArtifacts {
		if err := ensureTrackedRegularFile(rootDir, repoPath); err != nil {
			return err
		}
		sum, err := sha256HexFile(filepath.Join(rootDir, repoPath))
		if err != nil {
			return err
		}
		renderedHost = append(renderedHost, map[string]any{
			"repo_path": repoPath,
			"sha256":    sum,
		})
	}

	renderedRuntime := make([]map[string]any, 0, len(runtimeArtifacts))
	for _, artifact := range runtimeArtifacts {
		if err := ensureTrackedRegularFile(rootDir, artifact.RepoPath); err != nil {
			return err
		}
		sum, err := sha256HexFile(filepath.Join(rootDir, artifact.RepoPath))
		if err != nil {
			return err
		}
		renderedRuntime = append(renderedRuntime, map[string]any{
			"kind":         artifact.Kind,
			"repo_path":    artifact.RepoPath,
			"runtime_path": artifact.RuntimePath,
			"sha256":       sum,
		})
	}

	manifest := map[string]any{
		"schema_version":    2,
		"host_artifacts":    renderedHost,
		"runtime_artifacts": renderedRuntime,
	}
	return writeJSONFile(outputPath, manifest)
}

func ValidateControlPlaneManifest(manifestPath string) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	return validateControlPlaneManifestBytes(data)
}

// validateControlPlaneManifestBytes validates already-read control-plane
// manifest JSON. Split from ValidateControlPlaneManifest so the parse and
// validation path can be fuzzed directly on arbitrary bytes.
func validateControlPlaneManifestBytes(data []byte) error {
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	schemaVersion, ok := manifest["schema_version"].(float64)
	if !ok || schemaVersion != 2 {
		return errors.New("control-plane manifest must use schema_version 2")
	}

	hostArtifacts, ok := manifest["host_artifacts"].([]any)
	if !ok || len(hostArtifacts) == 0 {
		return errors.New("control-plane manifest must include non-empty host_artifacts")
	}
	runtimeArtifacts, ok := manifest["runtime_artifacts"].([]any)
	if !ok || len(runtimeArtifacts) == 0 {
		return errors.New("control-plane manifest must include non-empty runtime_artifacts")
	}

	seenHost := map[string]struct{}{}
	for _, raw := range hostArtifacts {
		entry, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("unexpected host artifact shape: %v", raw)
		}
		if len(entry) != 2 {
			return fmt.Errorf("unexpected host artifact shape: %v", entry)
		}
		repoPath, ok := entry["repo_path"].(string)
		if !ok || repoPath == "" {
			return fmt.Errorf("unexpected host artifact shape: %v", entry)
		}
		if _, exists := seenHost[repoPath]; exists {
			return fmt.Errorf("duplicate host artifact path: %s", repoPath)
		}
		seenHost[repoPath] = struct{}{}
		sha256Value, ok := entry["sha256"].(string)
		if !ok || !isHexDigest(sha256Value) {
			return fmt.Errorf("invalid host artifact digest: %v", entry)
		}
	}

	seenRuntime := map[string]struct{}{}
	for _, raw := range runtimeArtifacts {
		entry, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("runtime artifact is missing data: %v", raw)
		}
		for _, key := range []string{"kind", "repo_path", "runtime_path", "sha256"} {
			if _, exists := entry[key]; !exists {
				return fmt.Errorf("runtime artifact is missing %s: %v", key, entry)
			}
		}
		runtimePath, ok := entry["runtime_path"].(string)
		if !ok || !strings.HasPrefix(runtimePath, "/") {
			return fmt.Errorf("runtime artifact path must be absolute: %v", entry)
		}
		if _, exists := seenRuntime[runtimePath]; exists {
			return fmt.Errorf("duplicate runtime artifact path: %s", runtimePath)
		}
		seenRuntime[runtimePath] = struct{}{}
		sha256Value, ok := entry["sha256"].(string)
		if !ok || !isHexDigest(sha256Value) {
			return fmt.Errorf("invalid runtime artifact digest: %v", entry)
		}
	}
	return nil
}

func ControlPlaneParityRows(manifestPath string) ([]string, error) {
	var manifest map[string]any
	if err := readJSONFile(manifestPath, &manifest); err != nil {
		return nil, err
	}
	runtimeArtifacts, ok := manifest["runtime_artifacts"].([]any)
	if !ok {
		return nil, errors.New("control-plane manifest must include runtime_artifacts")
	}
	runtimePaths := map[string]struct{}{}
	for _, raw := range runtimeArtifacts {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		runtimePath, _ := entry["runtime_path"].(string)
		if runtimePath != "" {
			runtimePaths[runtimePath] = struct{}{}
		}
	}

	rows := make([]string, 0, 4)
	for _, provider := range []string{providerid.Codex, providerid.Claude, providerid.Copilot, providerid.Gemini} {
		prefix := "/opt/workcell/adapters/" + provider + "/"
		for runtimePath := range runtimePaths {
			if strings.HasPrefix(runtimePath, prefix) {
				rows = append(rows, "prefix\t"+provider+"\t"+prefix)
				break
			}
		}
	}

	pathRequirements := []struct {
		label       string
		runtimePath string
	}{
		{label: "claude-managed-settings", runtimePath: "/etc/claude-code/managed-settings.json"},
		{label: "codex-requirements", runtimePath: "/etc/codex/requirements.toml"},
		{label: "gemini-system-settings", runtimePath: "/etc/gemini-cli/settings.json"},
		{label: "gemini-env-guard", runtimePath: "/usr/local/libexec/workcell/gemini-env-guard.mjs"},
		{label: "gemini-admin-policy", runtimePath: "/etc/gemini-cli/policies/workcell.toml"},
		{label: "development-wrapper", runtimePath: "/usr/local/libexec/workcell/development-wrapper.sh"},
		{label: "detached-stdin-wrapper", runtimePath: "/usr/local/libexec/workcell/detached-stdin-wrapper.sh"},
		{label: "sudo-wrapper", runtimePath: "/usr/local/libexec/workcell/sudo-wrapper.sh"},
	}
	for _, requirement := range pathRequirements {
		if _, ok := runtimePaths[requirement.runtimePath]; ok {
			rows = append(rows, "path\t"+requirement.label+"\t"+requirement.runtimePath)
		}
	}
	return rows, nil
}

func GenerateBuilderEnvironmentManifest(
	outputPath, buildkitImage, buildxVersionTarget, cosignVersionTarget, qemuImage, syftVersionTarget, buildxVersion, buildxInspect, dockerVersionJSON, qemuVersion, cosignVersion, curlVersion, gitVersion, gzipVersion, syftVersion, tarVersion string,
) error {
	var dockerVersion any
	if err := json.Unmarshal([]byte(dockerVersionJSON), &dockerVersion); err != nil {
		return err
	}

	builder := map[string]any{
		"buildkit_image":        buildkitImage,
		"buildx_inspect":        buildxInspect,
		"buildx_version_target": buildxVersionTarget,
		"buildx_version":        buildxVersion,
		"cosign_version_target": cosignVersionTarget,
		"cosign_version":        cosignVersion,
		"curl_version":          curlVersion,
		"docker_version":        dockerVersion,
		"git_version":           gitVersion,
		"gzip_version":          gzipVersion,
		"syft_version_target":   syftVersionTarget,
		"syft_version":          syftVersion,
		"tar_version":           tarVersion,
	}
	if qemuImage != "" {
		builder["qemu"] = map[string]any{
			"image":   qemuImage,
			"version": qemuVersion,
		}
	}

	manifest := map[string]any{
		"schema_version": 1,
		"builder":        builder,
	}
	return writeJSONFile(outputPath, manifest)
}

func GenerateBuildInputManifest(
	dockerfilePath, packageJSONPath, packageLockPath, outputPath, buildRef string, sourceDateEpoch int64, requireTracked bool,
) error {
	rootDir := resolveRepoRootFromDockerfile(dockerfilePath)
	dockerfile, err := readText(dockerfilePath)
	if err != nil {
		return err
	}
	packageJSONText, err := readText(packageJSONPath)
	if err != nil {
		return err
	}
	packageLockText, err := readText(packageLockPath)
	if err != nil {
		return err
	}

	nodeBaseImage, err := ExtractDockerfileArg(dockerfilePath, "NODE_BASE_IMAGE")
	if err != nil {
		return err
	}
	debianBootstrap, err := ReadDebianBootstrapManifest(filepath.Join(rootDir, filepath.FromSlash(DebianBootstrapManifestRelPath)))
	if err != nil {
		return fmt.Errorf("read Debian bootstrap manifest: %w", err)
	}
	debianBootstrapManifestText := renderDebianBootstrapManifest(debianBootstrap)
	claudeVersion, err := ExtractDockerfileArg(dockerfilePath, "CLAUDE_VERSION")
	if err != nil {
		return err
	}
	codexVersion, err := ExtractDockerfileArg(dockerfilePath, "CODEX_VERSION")
	if err != nil {
		return err
	}
	copilotVersion, err := ExtractDockerfileArg(dockerfilePath, "COPILOT_VERSION")
	if err != nil {
		return err
	}

	claudeAssets := map[string]any{}
	for _, target := range []struct {
		arch     string
		platform string
	}{
		{arch: "arm64", platform: "linux-arm64"},
		{arch: "amd64", platform: "linux-x64"},
	} {
		sha, err := ExtractClaudeSHA(dockerfilePath, target.arch)
		if err != nil {
			return err
		}
		claudeAssets[target.arch] = map[string]any{
			"platform": target.platform,
			"sha256":   sha,
			"url": "https://storage.googleapis.com/claude-code-dist-86c565f3-f756-42ad-8dfa-d59b1c096819/claude-code-releases/" +
				claudeVersion + "/" + target.platform + "/claude",
		}
	}

	codexAssets, err := codexBuildInputAssets(dockerfilePath, codexVersion)
	if err != nil {
		return err
	}

	copilotAssets := map[string]any{}
	for _, target := range []struct {
		arch     string
		platform string
	}{
		{arch: "arm64", platform: "linux-arm64"},
		{arch: "amd64", platform: "linux-x64"},
	} {
		sha, err := ExtractCopilotSHA(dockerfilePath, target.arch)
		if err != nil {
			return err
		}
		copilotAssets[target.arch] = map[string]any{
			"platform": target.platform,
			"sha256":   sha,
			"url": "https://github.com/github/copilot-cli/releases/download/v" +
				copilotVersion + "/copilot-" + target.platform + ".tar.gz",
		}
	}

	var packageJSON map[string]any
	if err := json.Unmarshal([]byte(packageJSONText), &packageJSON); err != nil {
		return err
	}
	var packageLock map[string]any
	if err := json.Unmarshal([]byte(packageLockText), &packageLock); err != nil {
		return err
	}

	dependencies := map[string]any{}
	rawDependencies, _ := packageJSON["dependencies"].(map[string]any)
	lockPackages, _ := packageLock["packages"].(map[string]any)
	for _, name := range sortedKeys(rawDependencies) {
		pkgEntry, ok := lockPackages["node_modules/"+name].(map[string]any)
		if !ok {
			return fmt.Errorf("missing pinned package entry for %s", name)
		}
		version, _ := pkgEntry["version"].(string)
		resolved, _ := pkgEntry["resolved"].(string)
		integrity, _ := pkgEntry["integrity"].(string)
		dependencies[name] = map[string]any{
			"version":   version,
			"resolved":  resolved,
			"integrity": integrity,
		}
	}

	runtimeContextPaths, err := runtimeBuildContextPaths(rootDir, requireTracked)
	if err != nil {
		return err
	}
	runtimeContextInputs, err := digestMap(rootDir, runtimeContextPaths)
	if err != nil {
		return err
	}

	trackedFiles, tracked, err := gitTrackedFiles(rootDir)
	if err != nil {
		return err
	}
	excludedPrefixes := []string{
		"dist/",
		"tmp/",
		"runtime/container/providers/node_modules/",
		"runtime/container/rust/target/",
	}
	runtimeContextSet := map[string]struct{}{}
	for _, path := range runtimeContextPaths {
		runtimeContextSet[path] = struct{}{}
	}

	var verificationPaths []string
	if !tracked {
		verificationPaths, err = walkRepoFiles(rootDir)
		if err != nil {
			return err
		}
		verificationPaths = filterVerificationPaths(verificationPaths, runtimeContextSet, excludedPrefixes)
	} else {
		verificationPaths = filterVerificationPaths(trackedFiles, runtimeContextSet, excludedPrefixes)
	}
	verificationInputs, err := digestMap(rootDir, verificationPaths)
	if err != nil {
		return err
	}

	manifest := map[string]any{
		"schema_version": 1,
		"build": map[string]any{
			"ref":               buildRef,
			"source_date_epoch": sourceDateEpoch,
		},
		"runtime": map[string]any{
			"dockerfile_sha256": sha256HexString(dockerfile),
			"node_base_image":   nodeBaseImage,
			"debian_snapshot":   debianBootstrap.Snapshot,
			"debian_bootstrap": map[string]any{
				"manifest_sha256":        sha256HexString(debianBootstrapManifestText),
				"openssl_amd64_path":     debianBootstrap.OpenSSLAMD64Path,
				"openssl_amd64_sha256":   debianBootstrap.OpenSSLAMD64SHA256,
				"openssl_arm64_path":     debianBootstrap.OpenSSLARM64Path,
				"openssl_arm64_sha256":   debianBootstrap.OpenSSLARM64SHA256,
				"ca_certificates_path":   debianBootstrap.CACertificatesPath,
				"ca_certificates_sha256": debianBootstrap.CACertificatesSHA256,
			},
			providerid.Claude: map[string]any{
				"version": claudeVersion,
				"assets":  claudeAssets,
			},
			providerid.Codex: map[string]any{
				"version": codexVersion,
				"assets":  codexAssets,
			},
			providerid.Copilot: map[string]any{
				"version": copilotVersion,
				"assets":  copilotAssets,
			},
			"providers": map[string]any{
				"package_json_sha256": sha256HexString(packageJSONText),
				"package_lock_sha256": sha256HexString(packageLockText),
				"dependencies":        dependencies,
			},
			"context_inputs": runtimeContextInputs,
		},
		"verification": map[string]any{
			"inputs": verificationInputs,
		},
	}
	return writeJSONFile(outputPath, manifest)
}

func runtimeBuildContextPaths(rootDir string, requireTracked bool) ([]string, error) {
	paths := []string{".dockerignore", "go.mod", "go.sum"}
	directories, err := runtimeBuildContextDirectories(rootDir)
	if err != nil {
		return nil, err
	}
	for _, directory := range directories {
		files, err := walkFiles(rootDir, filepath.FromSlash(directory), "node_modules", "target")
		if err != nil {
			return nil, err
		}
		paths = append(paths, files...)
	}
	return gitTrackedSubset(rootDir, paths, requireTracked)
}

// runtimeBuildContextDirectories returns each directory that .dockerignore
// admits into the runtime build context with a "!dir/**" line, so the build
// input manifest binds exactly what the Dockerfile can copy. The pinned-inputs
// validator holds .dockerignore to its reviewed text, so it owns the list.
func runtimeBuildContextDirectories(rootDir string) ([]string, error) {
	text, err := readText(filepath.Join(rootDir, ".dockerignore"))
	if err != nil {
		return nil, err
	}
	var directories []string
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(line, "!"); ok {
			if directory, ok := strings.CutSuffix(rest, "/**"); ok {
				directories = append(directories, directory)
			}
		}
	}
	if len(directories) == 0 {
		return nil, errors.New(".dockerignore admits no directory into the runtime build context")
	}
	return directories, nil
}

func sha256HexString(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func filterVerificationPaths(paths []string, runtimeContextSet map[string]struct{}, excludedPrefixes []string) []string {
	filtered := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, ok := runtimeContextSet[path]; ok {
			continue
		}
		skip := false
		for _, prefix := range excludedPrefixes {
			if strings.HasPrefix(path, prefix) {
				skip = true
				break
			}
		}
		if !skip {
			filtered = append(filtered, path)
		}
	}
	return filtered
}

func sortedKeys(values map[string]any) []string {
	return slices.Sorted(maps.Keys(values))
}
