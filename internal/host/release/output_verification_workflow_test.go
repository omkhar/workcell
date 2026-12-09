// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

//go:build darwin || linux

package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestReleaseWorkflowVerifiesOutputsBeforePublication(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	workflow := string(data)

	var document struct {
		Jobs map[string]struct {
			Needs       yaml.Node         `yaml:"needs"`
			Permissions map[string]string `yaml:"permissions"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parse release workflow: %v", err)
	}

	verify, ok := document.Jobs["verify-release-outputs"]
	if !ok {
		t.Fatal("release workflow is missing verify-release-outputs")
	}
	if !workflowNeedsJob(verify.Needs, "tag-policy") || !workflowNeedsJob(verify.Needs, "sign-release") {
		t.Fatal("verify-release-outputs must depend on tag-policy and sign-release")
	}
	if len(verify.Permissions) != 4 ||
		verify.Permissions["actions"] != "read" ||
		verify.Permissions["attestations"] != "read" ||
		verify.Permissions["contents"] != "read" ||
		verify.Permissions["packages"] != "read" {
		t.Fatalf("verify-release-outputs permissions = %#v, want four read-only permissions", verify.Permissions)
	}

	publish, ok := document.Jobs["publish-github-release"]
	if !ok || !workflowNeedsJob(publish.Needs, "verify-release-outputs") {
		t.Fatal("publisher must depend on verify-release-outputs")
	}
	if len(publish.Permissions) != 4 ||
		publish.Permissions["actions"] != "read" ||
		publish.Permissions["attestations"] != "read" ||
		publish.Permissions["contents"] != "write" ||
		publish.Permissions["packages"] != "read" {
		t.Fatalf("publish-github-release permissions = %#v, want read verification permissions plus contents write", publish.Permissions)
	}
	if strings.Count(workflow, "./scripts/verify-release-outputs.sh") != 2 {
		t.Fatalf("release workflow verifier invocation count = %d, want independent and pre-publication checks", strings.Count(workflow, "./scripts/verify-release-outputs.sh"))
	}
	if strings.Count(workflow, `--source-digest "${RELEASE_COMMIT}"`) != 2 {
		t.Fatal("both release-output checks must bind proofs to the tag commit")
	}
	if strings.Count(workflow, `--workflow-digest "${GITHUB_WORKFLOW_SHA}"`) != 2 {
		t.Fatal("both release-output checks must bind proofs to the trusted workflow commit")
	}
	if strings.Count(workflow, "sigstore/cosign-installer@756fe2d284c7292c4e9b62c8a28f1e5629c59532") != 6 {
		t.Fatalf("Cosign installer count = %d, want upstream verification in preflight and assembly, signing, independent verification, and pre-publication verification coverage", strings.Count(workflow, "sigstore/cosign-installer@756fe2d284c7292c4e9b62c8a28f1e5629c59532"))
	}
}

// The v1.0.4 Release run stopped in the assembly job: it ran the upstream
// Codex verifier, which needs cosign on the trusted PATH, and had no cosign.
func TestReleaseWorkflowJobsThatVerifyCodexInstallCosignFirst(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Jobs map[string]struct {
			Steps []struct {
				Uses string `yaml:"uses"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("parse release workflow: %v", err)
	}
	verifiers := 0
	for name, job := range document.Jobs {
		installed, exposed := false, false
		for _, step := range job.Steps {
			installed = installed || strings.HasPrefix(step.Uses, "sigstore/cosign-installer@")
			exposed = exposed || (installed && strings.Contains(step.Run, `"$(command -v cosign)" /usr/local/bin/cosign`))
			if !strings.Contains(step.Run, "./scripts/verify-upstream-codex-release.sh") {
				continue
			}
			verifiers++
			if !exposed {
				t.Errorf("job %s runs verify-upstream-codex-release.sh before it installs cosign in /usr/local/bin", name)
			}
		}
	}
	if verifiers != 2 {
		t.Fatalf("jobs that run verify-upstream-codex-release.sh = %d, want preflight and release", verifiers)
	}
}
