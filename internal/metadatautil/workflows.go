// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/omkhar/workcell/internal/tomlsubset"
	"gopkg.in/yaml.v3"
)

// workflowDocument and the job and step types under it are closed: decodeWorkflow
// rejects a key they do not name. A validator that pins the fields it thought of
// misses the next one, such as a job-level if: false, so every key GitHub reads
// must be one the validators can see.
type workflowDocument struct {
	Name        string                 `yaml:"name"`
	On          yaml.Node              `yaml:"on"`
	Permissions yaml.Node              `yaml:"permissions"`
	Concurrency yaml.Node              `yaml:"concurrency"`
	Env         map[string]string      `yaml:"env"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
	Def         workflowDefaults       `yaml:"defaults"`
}
type workflowDefaults struct{ Run map[string]string }

type workflowNodeDocument struct {
	Env      map[string]string    `yaml:"env"`
	Jobs     map[string]yaml.Node `yaml:"jobs"`
	Defaults struct {
		Run struct {
			Shell string `yaml:"shell"`
		} `yaml:"run"`
	} `yaml:"defaults"`
}

type workflowJob struct {
	Name        string            `yaml:"name"`
	If          yaml.Node         `yaml:"if"`
	Timeout     yaml.Node         `yaml:"timeout-minutes"`
	Env         map[string]string `yaml:"env"`
	Container   yaml.Node         `yaml:"container"`
	Services    yaml.Node         `yaml:"services"`
	Defaults    yaml.Node         `yaml:"defaults"`
	RunsOn      yaml.Node         `yaml:"runs-on"`
	Needs       yaml.Node         `yaml:"needs"`
	Environment struct {
		Name string `yaml:"name"`
		URL  string `yaml:"url"`
	} `yaml:"environment"`
	Outputs     map[string]string          `yaml:"outputs"`
	Permissions map[string]string          `yaml:"permissions"`
	Steps       []workflowStep             `yaml:"steps"`
	Strategy    workflowLaneRawJobStrategy `yaml:"strategy"`
}

type workflowStep struct {
	ID              string            `yaml:"id"`
	Name            string            `yaml:"name"`
	Shell           string            `yaml:"shell"`
	WorkDir         string            `yaml:"working-directory"`
	If              yaml.Node         `yaml:"if"`
	ContinueOnError any               `yaml:"continue-on-error"`
	Timeout         yaml.Node         `yaml:"timeout-minutes"`
	Uses            string            `yaml:"uses"`
	Env             map[string]string `yaml:"env"`
	Run             string            `yaml:"run"`
	With            map[string]string `yaml:"with"`
}

// decodeWorkflow decodes a workflow into the closed workflowDocument, so an
// unmodelled key is an error rather than a field no validator reads. Only the
// rederive step of a rederive job and the provider_refresh step of a refresh
// job may set a step timeout-minutes, and the upstream refresh validator pins
// each value.
func decodeWorkflow(content []byte) (workflowDocument, error) {
	var document workflowDocument
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&document); err != nil {
		return document, err
	}
	for name, job := range document.Jobs {
		for _, step := range job.Steps {
			if step.Timeout.Kind != 0 && name+" "+step.ID != "rederive rederive" && name+" "+step.ID != "refresh provider_refresh" {
				return document, fmt.Errorf("job %s sets a step timeout-minutes, which only the rederive step may set (and provider_refresh in refresh)", name)
			}
		}
	}
	return document, nil
}

// stepRuns returns the script a step is proved to run. GitHub skips a step
// whose if: is false, so a conditional step proves nothing about the commands
// in it.
func stepRuns(step workflowStep) string {
	if step.If.Kind != 0 {
		return ""
	}
	return step.Run
}

// This digest covers the complete parsed sign-release job, including its pins
// step and the publisher's tool-pin bindings, plus the registry it publishes to,
// the shell its run steps inherit, and the ORAS version and digest from
// policy/tool-pins.toml. It rejects unknown fields, reordered steps, changed
// commands, changed action inputs, a rebound publisher, a redirected registry,
// a weakened shell default, and an ORAS pin change that this digest does not
// record.
const releaseSignerContractSHA256 = "437f78a740799c9c8e440d4dd1c57d4d18f0332c649e1976b31f12d6e0540a02"

// CollectWorkflowJobNames lists every job's check name. It reads job names
// only, so it decodes openly: a valid key such as run-name or a reusable job's
// uses must not stop the status-check scan; the security validators keep the
// closed decodeWorkflow.
func CollectWorkflowJobNames(content []byte) ([]string, error) {
	var document workflowDocument
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(document.Jobs))
	for _, job := range document.Jobs {
		name := strings.TrimSpace(job.Name)
		if name == "" {
			continue
		}
		// A matrix job's name: is a template such as "Hostile environment
		// (${{ matrix.axis }})", and GitHub reports one check context per
		// matrix leg.  Expand the template against matrix.include so every
		// concrete leg name (e.g. "Hostile environment (tmpdir)") can match a
		// required status-check context.  Non-matrix jobs expand to the single
		// unchanged name.
		for _, matrix := range workflowLaneExpandMatrix(job.Strategy.Matrix.Include) {
			names = append(names, workflowLaneRenderJobName(name, matrix))
		}
	}
	return names, nil
}

// verifyReleaseOutputsScript is the release output verifier the publication
// gate requires the independent verification job to execute.
const verifyReleaseOutputsScript = "./scripts/verify-release-outputs.sh"

// auditHostedControlsScript and publishGitHubReleaseScript are the two commands
// the final publication step must run, in that order, around the credential
// unset that separates them.
const (
	auditHostedControlsScript  = "./scripts/run-hosted-controls-audit.sh"
	publishGitHubReleaseScript = "./scripts/publish-github-release.sh"
)

// ValidateReleaseWorkflowPublicationGate keeps the privileged hosted-controls
// credential in a minimal final job and requires its fresh check to complete
// immediately before the default-token publisher runs.
func ValidateReleaseWorkflowPublicationGate(workflowText string) error {
	document, err := decodeWorkflow([]byte(workflowText))
	if err != nil {
		return fmt.Errorf("parse release publication gate: %w", err)
	}
	if overridesHostedControlsPolicyPath(document) {
		return errors.New("release workflow must not override the reviewed GitHub hosted-controls policy path")
	}
	releaseJob, ok := document.Jobs["release"]
	if !ok {
		return errors.New("release workflow must define the release artifact job")
	}
	if releaseJob.Permissions["contents"] != "read" {
		return errors.New("release artifact job must keep contents permission read-only")
	}
	verifyJob, ok := document.Jobs["verify-release-outputs"]
	if !ok {
		return errors.New("release workflow must define the independent verify-release-outputs job")
	}
	if verifyJob.Needs.Kind != yaml.SequenceNode || len(verifyJob.Needs.Content) != 2 ||
		verifyJob.Needs.Content[0].Value != "tag-policy" || verifyJob.Needs.Content[1].Value != "sign-release" {
		return errors.New("release output verification job must depend directly on tag-policy and the signing job")
	}
	if len(verifyJob.Permissions) != 4 || verifyJob.Permissions["actions"] != "read" ||
		verifyJob.Permissions["attestations"] != "read" || verifyJob.Permissions["contents"] != "read" ||
		verifyJob.Permissions["packages"] != "read" {
		return errors.New("release output verification job must grant only read permissions for artifacts, attestations, contents, and packages")
	}
	// Read the invocation the shell really runs. A statement-start scan still
	// accepts the script inside a heredoc body, an unrun branch or a function
	// body, because each of those keeps the line that starts with it.
	if verifyJob.If.Kind+releaseJob.If.Kind != 0 {
		return errors.New("release and output verification jobs must run unconditionally")
	}
	verificationFound := slices.ContainsFunc(verifyJob.Steps, func(step workflowStep) bool {
		return len(ShellInvocations(stepRuns(step), verifyReleaseOutputsScript)) > 0
	})
	if !verificationFound {
		return errors.New("release output verification job must run verify-release-outputs.sh")
	}
	publishJob, ok := document.Jobs["publish-github-release"]
	if !ok {
		return errors.New("release workflow must define the final publish-github-release job")
	}
	if publishJob.Needs.Kind != yaml.SequenceNode || len(publishJob.Needs.Content) != 3 ||
		publishJob.Needs.Content[0].Value != "tag-policy" || publishJob.Needs.Content[1].Value != "sign-release" ||
		publishJob.Needs.Content[2].Value != "verify-release-outputs" {
		return errors.New("final GitHub release publication job must depend directly on tag-policy, the signing job, and output verification")
	}
	if publishJob.If.Kind != 0 {
		return errors.New("final GitHub release publication job must run unconditionally")
	}
	if publishJob.Environment.Name != "hosted-controls-audit" {
		return errors.New("final GitHub release publication job must run in hosted-controls-audit")
	}
	if len(publishJob.Permissions) != 4 || publishJob.Permissions["actions"] != "read" ||
		publishJob.Permissions["attestations"] != "read" || publishJob.Permissions["contents"] != "write" ||
		publishJob.Permissions["packages"] != "read" {
		return errors.New("final GitHub release publication job must grant only read verification permissions and contents: write")
	}
	for _, step := range publishJob.Steps {
		if step.Name != "Recheck hosted controls and publish GitHub release assets" {
			continue
		}
		if step.Env["WORKCELL_HOSTED_CONTROLS_REQUIRED"] != "1" ||
			step.Env["WORKCELL_HOSTED_CONTROLS_TOKEN"] != "${{ secrets.WORKCELL_HOSTED_CONTROLS_TOKEN }}" ||
			step.Env["GITHUB_TOKEN"] != "${{ github.token }}" {
			return errors.New("final GitHub release publication step must receive the required hosted-controls token and separate default mutation token")
		}
		// Each of the three must be an invocation the shell runs, not text that
		// names it: a heredoc body, an unrun branch or a longer option leaves
		// the text in place while the credential stays live. The argument
		// checks compare whole words, so a longer name is a different command.
		audit := ShellInvocations(stepRuns(step), auditHostedControlsScript)
		unset := ShellInvocations(stepRuns(step), "unset WORKCELL_HOSTED_CONTROLS_TOKEN")
		publish := ShellInvocations(stepRuns(step), publishGitHubReleaseScript)
		if len(audit) == 0 || len(unset) == 0 || len(publish) != 1 ||
			// The audit takes the repository and nothing else. It rejects a
			// second argument before it audits anything, and a || true after
			// it would let the step publish on that refusal, so a membership
			// test over its arguments is not enough.
			len(audit[0].Args) != 1 || audit[0].Args[0] != "${GITHUB_REPOSITORY}" ||
			!publisherBindsVerifiedTag(publish[0].Args) {
			return errors.New("final GitHub release publication step must recheck hosted controls, unset its credential, then invoke the explicit preverified publisher")
		}
		// All three run, so compare the positions the parser proves rather
		// than where the three names first appear in the text: a comment can
		// name them in this order while the step mutates the release first.
		if unset[0].Position <= audit[0].Position || publish[0].Position <= unset[0].Position {
			return errors.New("final GitHub release publication step must recheck hosted controls, unset its credential, then invoke the explicit preverified publisher")
		}
		return nil
	}
	return errors.New("release workflow must combine the fresh hosted-controls check and GitHub release publication in one reviewed step")
}

// publisherBindsVerifiedTag reports whether the parsed publisher arguments name
// the verified tag, bind the annotated tag object it resolved to, and assert the
// preverified publication path. publish-github-release.sh reads all four by
// position and takes every later word as an asset, so a flag written after the
// assets is an asset name and the publisher is told the release is unverified.
func publisherBindsVerifiedTag(arguments []string) bool {
	return len(arguments) > 3 && arguments[0] == "${RELEASE_TAG}" &&
		arguments[1] == "--expected-tag-object" &&
		arguments[2] == "${RELEASE_TAG_OBJECT}" &&
		arguments[3] == "--immutable-releases-preverified-by-hosted-controls"
}

// hostedControlsPolicyPathVariable names the reviewed hosted-controls policy
// path. The release workflow must never redirect it.
const hostedControlsPolicyPathVariable = "WORKCELL_GITHUB_HOSTED_CONTROLS_POLICY_PATH"

// overridesHostedControlsPolicyPath reports whether the parsed workflow sets the
// policy path where it would take effect: a workflow, job, or step environment,
// or an executable assignment in a run block. A mention in a comment changes
// nothing and must not fail the gate.
func overridesHostedControlsPolicyPath(document workflowDocument) bool {
	if _, ok := document.Env[hostedControlsPolicyPathVariable]; ok {
		return true
	}
	for _, job := range document.Jobs {
		if _, ok := job.Env[hostedControlsPolicyPathVariable]; ok {
			return true
		}
		for _, step := range job.Steps {
			if _, ok := step.Env[hostedControlsPolicyPathVariable]; ok {
				return true
			}
			if assignsInRun(step.Run, hostedControlsPolicyPathVariable) {
				return true
			}
		}
	}
	return false
}

var inlineComment = regexp.MustCompile(`(^|\s)#.*$`)

// assignsInRun reports whether a run block assigns name in an executable
// statement, directly, as a command prefix, or through export or env. Comments
// are removed first, so a mention in one does not count.
func assignsInRun(script, name string) bool {
	for line := range strings.Lines(script) {
		statement := strings.TrimSpace(inlineComment.ReplaceAllString(strings.TrimSpace(line), ""))
		words := strings.Fields(statement)
		if len(words) == 0 {
			continue
		}
		// export and env both carry their own options before the assignments
		// they apply, so neither the leading word nor an option ends the run.
		// Every word of such a statement is examined rather than only the
		// leading assignments.
		// Every builtin that can carry an assignment past its own name.
		if slices.Contains([]string{"export", "env", "declare", "typeset", "readonly", "local"}, words[0]) {
			if slices.ContainsFunc(words[1:], func(word string) bool { return assignsWord(word, name) }) {
				return true
			}
			continue
		}
		if slices.ContainsFunc(words[:assignmentPrefix(words)], func(word string) bool { return assignsWord(word, name) }) {
			return true
		}
	}
	return false
}

// assignsWord reports whether one shell word assigns name. Bash strips the
// quotes before it reads the assignment, so a leading quote must not hide it.
func assignsWord(word, name string) bool {
	return strings.HasPrefix(strings.TrimLeft(word, `'"`), name+"=")
}

// ReleaseSignerPins are the policy/tool-pins.toml values the signer installs
// its OCI publisher from. The signer contract digest covers them, so a change
// to either needs a reviewed change to releaseSignerContractSHA256.
type ReleaseSignerPins struct {
	OrasVersion          string
	OrasLinuxAMD64SHA256 string
}

// LoadReleaseSignerPins reads the signer's pins from a tool pin policy file.
func LoadReleaseSignerPins(policyPath string) (ReleaseSignerPins, error) {
	pins, err := loadToolPins(policyPath)
	if err != nil {
		return ReleaseSignerPins{}, err
	}
	return ReleaseSignerPins{OrasVersion: pins.OrasVersion, OrasLinuxAMD64SHA256: pins.OrasLinuxAMD64SHA256}, nil
}

func ValidateReleaseWorkflowAuthoritySplit(workflowText string, signerPins ReleaseSignerPins) error {
	document, err := decodeWorkflow([]byte(workflowText))
	if err != nil {
		return fmt.Errorf("parse release authority split: %w", err)
	}
	if err := validateUnprivilegedReleaseJobs(document); err != nil {
		return err
	}
	if err := validateReleaseSigner(document); err != nil {
		return err
	}
	if err := validateReleaseAssembly(document); err != nil {
		return err
	}
	return validateReleaseSignerContract(workflowText, signerPins)
}

// validateReleaseAssembly reads the parsed release job so that a comment or an
// unrelated job naming the commands cannot satisfy the assembly requirements.
func validateReleaseAssembly(document workflowDocument) error {
	if document.Jobs["release"].If.Kind != 0 {
		return errors.New("release job must run unconditionally to copy both platform images and assemble the multi-arch index")
	}
	steps := document.Jobs["release"].Steps
	if !slices.ContainsFunc(steps, func(step workflowStep) bool {
		var targets []string
		for _, invocation := range ShellInvocations(stepRuns(step), "oras cp --recursive --from-oci-layout") {
			if at := slices.Index(invocation.Args, "--to-oci-layout"); at >= 0 && at+1 < len(invocation.Args) {
				targets = append(targets, invocation.Args[at+1])
			}
		}
		return slices.Contains(targets, "dist/release-image:amd64") &&
			slices.Contains(targets, "dist/release-image:arm64")
	}) {
		return errors.New("release job must copy both platform images into the release OCI layout it indexes")
	}
	if !slices.ContainsFunc(steps, func(step workflowStep) bool {
		return len(ShellInvocations(stepRuns(step), "oras manifest index create --oci-layout")) > 0
	}) {
		return errors.New("release job must assemble the multi-arch index in an OCI layout")
	}
	return nil
}

func validateUnprivilegedReleaseJobs(document workflowDocument) error {
	for _, name := range []string{"build-amd64-image", "build-arm64-image", "bind-release-subjects", "release"} {
		job, ok := document.Jobs[name]
		if !ok || len(job.Permissions) != 1 || job.Permissions["contents"] != "read" {
			return fmt.Errorf("release job %s must grant only contents: read", name)
		}
	}
	return nil
}

func validateReleaseSigner(document workflowDocument) error {
	signer, ok := document.Jobs["sign-release"]
	if !ok {
		return errors.New("release workflow must define sign-release")
	}
	expected := map[string]string{"artifact-metadata": "write", "attestations": "write", "contents": "read", "id-token": "write", "packages": "write"}
	if signer.Environment.Name != "release" || !maps.Equal(signer.Permissions, expected) {
		return errors.New("sign-release must use the release environment and exact publication permissions")
	}
	if !needsExactly(signer.Needs, []string{"tag-policy", "preflight", "bind-release-subjects", "preflight-amd64-repro", "preflight-arm64-repro", "release"}) {
		return errors.New("sign-release must depend directly on policy, both platform preflights, and assembly")
	}
	return validateReleaseSignerInputs(signer)
}

// validateReleaseSignerInputs reads the parsed signer steps so that a comment or
// an unrelated job cannot satisfy the bound-input requirement.
func validateReleaseSignerInputs(signer workflowJob) error {
	var downloaded []string
	validates := false
	for _, step := range signer.Steps {
		if id, ok := step.With["artifact-ids"]; ok {
			downloaded = append(downloaded, id)
		}
		validates = validates || step.Name == "Validate privileged handoff"
	}
	if !slices.Equal(downloaded, []string{"${{ needs.release.outputs.artifact_id }}", "${{ needs.bind-release-subjects.outputs.artifact_id }}"}) {
		return errors.New("sign-release must download exactly the bound release and subject artifacts by immutable id")
	}
	if !validates {
		return errors.New("sign-release must validate the privileged handoff before it publishes")
	}
	return nil
}

func validateReleaseSignerContract(workflowText string, signerPins ReleaseSignerPins) error {
	var document workflowNodeDocument
	if err := yaml.Unmarshal([]byte(workflowText), &document); err != nil {
		return err
	}
	signer, ok := document.Jobs["sign-release"]
	if !ok {
		return errors.New("release workflow must define sign-release")
	}
	// The signer publishes to the workflow-level IMAGE_NAME, so the contract
	// covers it too. Swapping the registry destination for one the maintainer
	// did not review must break this digest. Privileged run steps also inherit
	// the workflow shell, so dropping -e there must break it too. The signer
	// installs its publisher from the ORAS pins in policy/tool-pins.toml. The
	// job's pins step and its bindings are part of the signer node, and the
	// pin values themselves are hashed here, so a new ORAS version or digest
	// needs a reviewed change to releaseSignerContractSHA256 as well as to
	// the policy file.
	content, err := yaml.Marshal(struct {
		Signer       yaml.Node `yaml:"sign-release"`
		RegistryName string    `yaml:"image-name"`
		ShellDefault string    `yaml:"shell-default"`
		OrasPins     []string  `yaml:"oras-pins"`
	}{
		Signer:       signer,
		RegistryName: document.Env["IMAGE_NAME"],
		ShellDefault: document.Defaults.Run.Shell,
		OrasPins:     []string{signerPins.OrasVersion, signerPins.OrasLinuxAMD64SHA256},
	})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(content)
	digest := hex.EncodeToString(sum[:])
	if digest != releaseSignerContractSHA256 {
		return fmt.Errorf("sign-release must match the exact privileged step contract: got %s", digest)
	}
	return nil
}

func needsExactly(node yaml.Node, expected []string) bool {
	return node.Kind == yaml.SequenceNode &&
		slices.EqualFunc(node.Content, expected, func(actual *yaml.Node, name string) bool { return actual.Value == name })
}

func CheckWorkflows(rootDir, policyPath string) error {
	if err := EnsureWorkflowTools(rootDir); err != nil {
		return err
	}

	policyText, err := readText(policyPath)
	if err != nil {
		return err
	}
	policy, err := tomlsubset.Parse(policyText, policyPath)
	if err != nil {
		return err
	}

	contexts, err := requireStringSliceTable(policy, "required_status_checks", "contexts", policyPath)
	if err != nil {
		return err
	}
	requiredJobNames := append([]string{}, contexts...)
	if len(requiredJobNames) == 0 {
		return fmt.Errorf("%s must define at least one required status-check context", policyPath)
	}

	workflowDir := filepath.Join(rootDir, ".github", "workflows")
	workflowPaths, err := filepath.Glob(filepath.Join(workflowDir, "*.yml"))
	if err != nil {
		return err
	}

	jobNames := map[string]struct{}{}
	for _, path := range workflowPaths {
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		names, err := CollectWorkflowJobNames(content)
		if err != nil {
			return fmt.Errorf("%s: parse workflow job names: %w", path, err)
		}
		for _, name := range names {
			jobNames[name] = struct{}{}
		}
	}

	missing := make([]string, 0)
	for _, expected := range requiredJobNames {
		if _, ok := jobNames[expected]; !ok {
			missing = append(missing, expected)
		}
	}
	slices.Sort(missing)
	if len(missing) > 0 {
		return fmt.Errorf(
			"workflow jobs are missing required status-check names from %s: %s",
			policyPath,
			strings.Join(missing, ", "),
		)
	}

	codeqlWorkflowPath := filepath.Join(workflowDir, "codeql.yml")
	codeqlWorkflow, err := readText(codeqlWorkflowPath)
	if err != nil {
		return err
	}
	if err := ValidateCodeQLWorkflow(codeqlWorkflow, codeqlWorkflowPath); err != nil {
		return err
	}

	releaseWorkflowPath := filepath.Join(workflowDir, "release.yml")
	releaseWorkflow, err := readText(releaseWorkflowPath)
	if err != nil {
		return err
	}
	if err := ValidateReleaseWorkflowCodeQLFlow(releaseWorkflow); err != nil {
		return err
	}
	return nil
}

func EnsureWorkflowTools(rootDir string) error {
	actionlintPath, err := exec.LookPath("actionlint")
	if err != nil {
		return fmt.Errorf("actionlint is required for workflow validation: %w", err)
	}
	zizmorPath, err := exec.LookPath("zizmor")
	if err != nil {
		return fmt.Errorf("zizmor is required for workflow validation: %w", err)
	}

	actionlintCmd := exec.Command(actionlintPath)
	actionlintCmd.Dir = rootDir
	if output, err := actionlintCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("actionlint failed: %w\n%s", err, strings.TrimSpace(string(output)))
	}

	workflowPaths, err := filepath.Glob(filepath.Join(rootDir, ".github", "workflows", "*.yml"))
	if err != nil {
		return err
	}
	zizmorArgs := []string{
		"--persona", "auditor",
		"--config", filepath.Join(rootDir, ".github", "zizmor.yml"),
	}
	zizmorArgs = append(zizmorArgs, workflowPaths...)
	zizmorCmd := exec.Command(
		zizmorPath,
		zizmorArgs...,
	)
	zizmorCmd.Dir = rootDir
	if output, err := zizmorCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("zizmor failed: %w\n%s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func ValidateCodeQLWorkflow(codeqlWorkflow, workflowPath string) error {
	if regexp.MustCompile(`(?s)- language: go\s+build-mode: none`).MatchString(codeqlWorkflow) {
		return fmt.Errorf("%s must not configure Go CodeQL with build-mode: none", workflowPath)
	}
	for _, needle := range []string{
		"- language: rust",
		"build-mode: none",
		"- language: javascript-typescript",
		"- language: go",
		"build-mode: autobuild",
		"github/codeql-action/init@",
		"github/codeql-action/autobuild@",
		"github/codeql-action/analyze@",
	} {
		if !strings.Contains(codeqlWorkflow, needle) {
			return fmt.Errorf("%s must contain %q", workflowPath, needle)
		}
	}
	return nil
}

func ValidateReleaseWorkflowCodeQLFlow(releaseWorkflow string) error {
	for _, needle := range []string{
		"name: Release CodeQL (${{ matrix.language }})",
		"- language: rust",
		"- language: javascript-typescript",
		"- language: go",
		"build-mode: autobuild",
		"github/codeql-action/autobuild@",
		"- codeql-preflight",
	} {
		if !strings.Contains(releaseWorkflow, needle) {
			return fmt.Errorf(".github/workflows/release.yml must contain %q", needle)
		}
	}
	if regexp.MustCompile(`(?s)- language: go\s+build-mode: none`).MatchString(releaseWorkflow) {
		return errors.New(".github/workflows/release.yml must not configure Go CodeQL with build-mode: none")
	}
	return nil
}

func ValidateCIWorkflowPRShapeFlow(ciWorkflow string) error {
	for _, needle := range []string{
		"name: Pull request shape",
		"fetch-depth: 0",
		"WORKCELL_PR_BASE_REF: ${{ github.event.pull_request.base.ref }}",
		"Check pull request shape",
		`./scripts/ci/job-pr-shape.sh --base "${WORKCELL_PR_BASE_REF}"`,
		"Skip outside pull requests",
		`PR shape gate applies only to pull requests.`,
	} {
		if !strings.Contains(ciWorkflow, needle) {
			return fmt.Errorf(".github/workflows/ci.yml must contain %q", needle)
		}
	}
	return nil
}

func ValidateReleaseWorkflowControlPlaneFlow(releaseWorkflow string) error {
	if !strings.Contains(releaseWorkflow, "dist/workcell-control-plane-preflight.json") {
		return errors.New(".github/workflows/release.yml must keep the reviewed control-plane manifest flow")
	}
	if !strings.Contains(releaseWorkflow, "run: ./scripts/generate-control-plane-manifest.sh dist/workcell-control-plane.json") {
		return errors.New(".github/workflows/release.yml must regenerate the published control-plane manifest under dist/workcell-control-plane.json")
	}
	if !regexp.MustCompile(`(?s)Verify control-plane manifest matches preflight.*?cmp -s \\\s+dist/workcell-control-plane\.json \\\s+dist/preflight/workcell-control-plane-preflight\.json`).MatchString(releaseWorkflow) {
		return errors.New(".github/workflows/release.yml must verify the published control-plane manifest against the preflight artifact")
	}
	return nil
}

// ValidateReleaseWorkflowGitHubAttestationFlow requires every reviewed release
// attestation to run unconditionally. A repository variable is mutable without
// review, so a workflow that reads one can be made to publish a release with no
// attestations at all; the only supported way to release without them is to
// review the change that removes them.
func ValidateReleaseWorkflowGitHubAttestationFlow(releaseWorkflow string) error {
	if strings.Contains(releaseWorkflow, "RELEASE_NO_ATTEST") || strings.Contains(releaseWorkflow, "WORKCELL_ENABLE_PRIVATE_GITHUB_ATTESTATIONS") ||
		strings.Contains(releaseWorkflow, "ENABLE_GITHUB_ATTESTATIONS_SUPPORTED") {
		return errors.New(".github/workflows/release.yml must not use mutable repository variables to skip GitHub attestations")
	}
	document, err := decodeWorkflow([]byte(releaseWorkflow))
	if err != nil {
		return fmt.Errorf("parse release attestation flow: %w", err)
	}
	if err := validateReleaseAttestationGuard(document); err != nil {
		return err
	}
	if err := validateReleaseAttestationSteps(document); err != nil {
		return err
	}
	for _, jobName := range []string{"verify-release-outputs", "publish-github-release"} {
		job, ok := document.Jobs[jobName]
		if !ok {
			return fmt.Errorf("release workflow must define the %s job", jobName)
		}
		if err := validateReleaseAttestationVerifier(job, jobName); err != nil {
			return err
		}
	}
	for _, needle := range []string{
		"subject-name: ${{ env.IMAGE_NAME }}",
		"sbom-path: dist/workcell-image.spdx.json",
		"subject-path: dist/${{ env.BUNDLE_NAME }}",
		"sbom-path: dist/workcell-source.spdx.json",
		"subject-path: dist/workcell.rb",
		"subject-path: dist/workcell-image.digest",
		"subject-path: dist/workcell-build-inputs.json",
		"subject-path: dist/workcell-control-plane.json",
		"subject-path: dist/workcell-builder-environment.json",
		"subject-path: dist/SHA256SUMS",
	} {
		if !strings.Contains(releaseWorkflow, needle) {
			return fmt.Errorf(".github/workflows/release.yml must contain %q", needle)
		}
	}
	return nil
}

// releaseAttestationEnvironmentPolicyScript is the whole body the attestation
// environment policy step must run. Comparing the script rather than a set of
// substrings rejects an extra branch that exits 0 on an unsupported repository.
const releaseAttestationEnvironmentPolicyScript = `if [[ "${REPOSITORY_VISIBILITY}" != "public" ]]; then
  echo "::error::Release requires GitHub attestations but they are not supported for this repository." >&2
  echo "::error::Publish the repository, or review a fork-specific workflow and hosted-control policy change." >&2
  exit 1
fi`

// releaseAttestationVerificationScript is the whole body both release-output
// verification steps must run, including the --attestations argument that makes
// them check the attestations this flow requires the signer to publish.
const releaseAttestationVerificationScript = `set -euo pipefail
docker_config="$(mktemp -d "${RUNNER_TEMP}/workcell-docker-config.XXXXXX")"
chmod 0700 "${docker_config}"
trap 'rm -rf -- "${docker_config}"' EXIT
export DOCKER_CONFIG="${docker_config}"
printf '%s' "${GITHUB_TOKEN}" | docker login ghcr.io \
  --username "${GITHUB_REPOSITORY_OWNER}" \
  --password-stdin
verify_args=(
  --assets-dir dist
  --repo "${GITHUB_REPOSITORY}"
  --tag "${RELEASE_TAG}"
  --image-repository "${IMAGE_NAME}"
  --source-digest "${RELEASE_COMMIT}"
  --workflow-digest "${GITHUB_WORKFLOW_SHA}"
  --attestations
)
./scripts/verify-release-outputs.sh "${verify_args[@]}"`

// validateReleaseAttestationGuard requires the unprivileged release artifact job
// to refuse an environment that cannot attest, before it produces anything the
// signer would attest.
func validateReleaseAttestationGuard(document workflowDocument) error {
	guards := 0
	for _, step := range document.Jobs["release"].Steps {
		if step.Name != "Confirm attestation environment policy" {
			continue
		}
		guards++
		if step.If.Kind != 0 && strings.TrimSpace(step.If.Value) != "" {
			return errors.New("release artifact job must run the attestation environment policy step unconditionally")
		}
		if len(step.Env) != 1 || step.Env["REPOSITORY_VISIBILITY"] != "${{ github.event.repository.visibility }}" {
			return errors.New("release artifact job must bind repository visibility from the GitHub event in the attestation environment policy step")
		}
		if strings.TrimSpace(step.Run) != releaseAttestationEnvironmentPolicyScript {
			return errors.New("release artifact job must use the exact fail-closed public repository visibility check")
		}
	}
	if guards != 1 {
		return errors.New("release artifact job must contain exactly one attestation environment policy step")
	}
	return nil
}

// validateReleaseAttestationSteps keeps every attestation in the one privileged
// signing job, and keeps that job downstream of the guard above: sign-release
// runs only after the release artifact job it needs has confirmed the
// environment can attest.
func validateReleaseAttestationSteps(document workflowDocument) error {
	signer, ok := document.Jobs["sign-release"]
	if !ok {
		return errors.New("release workflow must define sign-release")
	}
	attestSteps := 0
	for _, step := range signer.Steps {
		if !strings.HasPrefix(step.Uses, "actions/attest@") {
			continue
		}
		attestSteps++
		if step.If.Kind != 0 && strings.TrimSpace(step.If.Value) != "" {
			return errors.New(".github/workflows/release.yml must run every reviewed actions/attest step without a mutable condition")
		}
	}
	if attestSteps != 10 {
		return errors.New(".github/workflows/release.yml must keep exactly ten reviewed GitHub attestation steps")
	}
	for jobName, job := range document.Jobs {
		if jobName == "sign-release" {
			continue
		}
		if slices.ContainsFunc(job.Steps, func(step workflowStep) bool { return strings.HasPrefix(step.Uses, "actions/attest@") }) {
			return fmt.Errorf("release workflow must keep every actions/attest step in the signing job, found one in %q", jobName)
		}
	}
	if !slices.ContainsFunc(signer.Needs.Content, func(need *yaml.Node) bool { return need.Value == "release" }) {
		return errors.New("release workflow must check attestation support before its first attestation step: sign-release must need the release artifact job")
	}
	return nil
}

// validateReleaseAttestationVerifier requires the exact verification body, so a
// release cannot be published after a check that dropped --attestations or that
// only ran on some condition.
func validateReleaseAttestationVerifier(job workflowJob, jobName string) error {
	verificationSteps := 0
	for _, step := range job.Steps {
		if !strings.Contains(step.Run, "./scripts/verify-release-outputs.sh") {
			continue
		}
		verificationSteps++
		if step.If.Kind != 0 && strings.TrimSpace(step.If.Value) != "" {
			return fmt.Errorf("%s job must run release-output attestation verification unconditionally", jobName)
		}
		if strings.TrimSpace(step.Run) != releaseAttestationVerificationScript {
			return fmt.Errorf("%s job must run the exact unconditional release-output attestation verification", jobName)
		}
	}
	if verificationSteps != 1 {
		return fmt.Errorf("%s job must contain exactly one release-output attestation verification step", jobName)
	}
	return nil
}

func ValidateMacOSInstallVerificationFlow(workflowText, workflowPath, artifactName, jobName string) error {
	for _, needle := range []string{
		fmt.Sprintf("name: %s", artifactName),
		jobName,
		"macos-26",
		"macos-15",
		"actions/upload-artifact@",
		"actions/download-artifact@",
		`"${bundle_dir}/scripts/install.sh"`,
		`"${bundle_dir}/scripts/uninstall.sh"`,
		"brew tap-new",
		"brew --repo",
		"brew install \"${tap_name}/workcell\"",
		"brew uninstall --force \"${tap_name}/workcell\"",
		"brew list --versions workcell",
	} {
		if !strings.Contains(workflowText, needle) {
			return fmt.Errorf("%s must contain %q", workflowPath, needle)
		}
	}

	if !strings.Contains(workflowText, "find dist/install -maxdepth 1 -type f -name 'workcell-*.tar.gz'") {
		return fmt.Errorf("%s must resolve the reviewed install-candidate bundle from the artifact download", workflowPath)
	}

	return nil
}

func ValidateUpstreamRefreshWorkflow(workflowText string) error {
	for _, needle := range []string{
		"name: Upstream refresh",
		"workflow_dispatch:",
		"./scripts/update-upstream-pins.sh --check",
		"./scripts/check-pinned-inputs.sh",
		"GITHUB_TOKEN: ${{ github.token }}",
		`token_file="$(mktemp "${RUNNER_TEMP}/workcell-github-api-token.XXXXXX")"`,
		`(umask 077 && printf '%s' "${GITHUB_TOKEN}" >"${token_file}")`,
		"unset GITHUB_TOKEN GH_TOKEN",
		`trap 'rm -f "${token_file}"' EXIT`,
		"actions/upload-artifact@",
		"name: upstream-refresh-candidate",
		"metadata.json",
		"gh issue",
		"persist-credentials: false",
		"fetch-depth: 0",
		"contents: read",
		"issues: write",
		"pull-requests: read",
		"sigstore/cosign-installer@",
		"cosign-release: ${{ steps.pins.outputs.cosign }}",
		`sudo install -m 0755 "$(command -v cosign)" /usr/local/bin/cosign`,
	} {
		if !strings.Contains(workflowText, needle) {
			return fmt.Errorf(".github/workflows/upstream-refresh.yml must contain %q", needle)
		}
	}
	for _, forbidden := range []string{
		"WORKCELL_UPSTREAM_REFRESH_GIT_NAME",
		"WORKCELL_UPSTREAM_REFRESH_GIT_EMAIL",
		"WORKCELL_UPSTREAM_REFRESH_GPG_FINGERPRINT",
		"WORKCELL_UPSTREAM_REFRESH_GPG_PRIVATE_KEY",
		"WORKCELL_UPSTREAM_REFRESH_GPG_KEY_ID",
		"gpg --batch --with-colons --list-secret-keys",
		"git commit -S",
		`git push "https://x-access-token:`,
	} {
		if strings.Contains(workflowText, forbidden) {
			return fmt.Errorf(".github/workflows/upstream-refresh.yml must not contain %q", forbidden)
		}
	}
	if err := validateManualPrivilegedWorkflowRef(workflowText, ".github/workflows/upstream-refresh.yml", "refresh"); err != nil {
		return err
	}
	return validateUpstreamRefreshJobs(workflowText)
}

const (
	upstreamRefreshPublishShell     = "bash --noprofile --norc -euo pipefail {0}"
	upstreamRefreshScopeGuardRun    = `./scripts/ci/upstream-refresh-scope-guard.sh "${RUNNER_TEMP}/candidate/provider/patch"`
	upstreamRefreshScopeGuardResult = "${{ steps.guard.outcome == 'success' && 'passed' || 'failed' }}"
	// The toolchain guard appends its verdict to the step output file only
	// when it passes, so the job output is that verdict or failed.
	upstreamRefreshToolchainGuardRun    = `./scripts/ci/upstream-refresh-scope-guard.sh --toolchain "${RUNNER_TEMP}/candidate/toolchain/patch" "${GITHUB_OUTPUT}"`
	upstreamRefreshToolchainGuardResult = "${{ steps.toolchain_guard.outcome == 'success' && steps.toolchain_guard.outputs.verdict || 'failed' }}"
	// The rederive step appends its verdict to the step output file only when
	// the toolchain updater, run again from the base, gave the candidate tree.
	upstreamRefreshRederiveResult = "${{ steps.rederive.outcome == 'success' && steps.rederive.outputs.verdict || 'failed' }}"
	upstreamRefreshRederiveRun    = `token_file="$(mktemp "${RUNNER_TEMP}/workcell-github-api-token.XXXXXX")"
(umask 077 && printf '%s' "${GITHUB_TOKEN}" >"${token_file}")
unset GITHUB_TOKEN GH_TOKEN
trap 'rm -f "${token_file}"' EXIT
WORKCELL_GITHUB_API_TOKEN_FILE="${token_file}" ./scripts/ci/upstream-refresh-rederive.sh "${RUNNER_TEMP}/candidate/toolchain" "${GITHUB_OUTPUT}"`
	// The rederive step times out before its job, so a slow re-derivation is a
	// step failure that holds the toolchain candidate, not a job timeout that
	// GitHub may report as cancelled.
	upstreamRefreshRederiveJobTimeout  = "20"
	upstreamRefreshRederiveStepTimeout = "15"
	// The provider step builds the runtime image. It times out before its
	// job, so a hung build fails only the provider kind.
	upstreamRefreshJobTimeout          = "50"
	upstreamRefreshProviderStepTimeout = "30"
	// publish runs when the rederive job failed, so a rederive failure holds
	// only the toolchain candidate. It needs a refresh and a scope guard that
	// succeeded, and it does not run in a cancelled run.
	upstreamRefreshPublishIf = "${{ !cancelled() && github.ref == 'refs/heads/main' && needs.refresh.result == 'success' && needs.scope-guard.result == 'success' && needs.refresh.outputs.candidate == 'true' }}"
	// A rederive job that did not succeed gives no verdict.
	upstreamRefreshRederiveInput = "${{ needs.rederive.result == 'success' && needs.rederive.outputs.toolchain || 'failed' }}"
)

var upstreamRefreshRederiveEnv = map[string]string{
	"GITHUB_TOKEN":                "${{ github.token }}",
	"WORKCELL_DEBIAN_PLAN_RECORD": "${{ runner.temp }}/upstream-refresh-rederive-debian-plan.json",
}

// validateUpstreamRefreshRederiveJob keeps the rederive job a read-only
// re-run of the toolchain updater. It holds only contents: read, needs only
// refresh, and is exactly the reviewed checkout, candidate download, and
// rederive steps, so no other step can write its verdict or replace its script.
func validateUpstreamRefreshRederiveJob(path string, rederive workflowJob) error {
	if !maps.Equal(rederive.Permissions, map[string]string{"contents": "read"}) {
		return fmt.Errorf("%s rederive job must grant exactly contents: read", path)
	}
	if !needsExactly(rederive.Needs, []string{"refresh"}) {
		return fmt.Errorf("%s rederive job must need exactly refresh", path)
	}
	if len(rederive.Env) != 0 || rederive.Defaults.Kind != 0 || rederive.Strategy.FailFast.Kind != 0 || len(rederive.Strategy.Matrix.Include) != 0 {
		return fmt.Errorf("%s rederive job must not set job env, defaults, or a strategy", path)
	}
	if rederive.Timeout.Kind != yaml.ScalarNode || rederive.Timeout.Value != upstreamRefreshRederiveJobTimeout {
		return fmt.Errorf("%s rederive job must set timeout-minutes: %s", path, upstreamRefreshRederiveJobTimeout)
	}
	if len(rederive.Outputs) != 1 || rederive.Outputs["toolchain"] != upstreamRefreshRederiveResult {
		return fmt.Errorf("%s rederive job must export only toolchain from the rederive step: %q", path, upstreamRefreshRederiveResult)
	}
	// Only the rederive step may carry its id or a step timeout.
	plain := func(step workflowStep) bool {
		return step.If.Kind == 0 && step.WorkDir == "" && step.ContinueOnError == nil && step.Shell == "" && step.ID == "" && step.Timeout.Kind == 0
	}
	steps := rederive.Steps
	if len(steps) != 3 || !upstreamRefreshReviewedUses(steps[0], true) || !plain(steps[0]) || !upstreamRefreshReviewedUses(steps[1], false) || !plain(steps[1]) {
		return fmt.Errorf("%s rederive job must be the reviewed checkout, candidate download, and rederive steps", path)
	}
	if step := steps[2]; step.ID != "rederive" || step.If.Kind != 0 || step.WorkDir != "" || step.ContinueOnError != true || step.Uses != "" || len(step.With) != 0 ||
		step.Shell != upstreamRefreshPublishShell || !maps.Equal(step.Env, upstreamRefreshRederiveEnv) || strings.TrimSpace(step.Run) != upstreamRefreshRederiveRun {
		return fmt.Errorf("%s rederive job must run the reviewed rederive step: %q", path, upstreamRefreshRederiveRun)
	}
	if step := steps[2]; step.Timeout.Kind != yaml.ScalarNode || step.Timeout.Value != upstreamRefreshRederiveStepTimeout {
		return fmt.Errorf("%s rederive step must set timeout-minutes: %s, below the job's %s", path, upstreamRefreshRederiveStepTimeout, upstreamRefreshRederiveJobTimeout)
	}
	return nil
}

var upstreamRefreshAppTokenInputs = map[string]string{
	"client-id":                "${{ secrets.WORKCELL_UPSTREAM_REFRESH_APP_CLIENT_ID }}",
	"private-key":              "${{ secrets.WORKCELL_UPSTREAM_REFRESH_APP_PRIVATE_KEY }}",
	"permission-contents":      "write",
	"permission-pull-requests": "write",
}

func upstreamRefreshReviewedUses(step workflowStep, checkout bool) bool {
	action, inputs := "actions/download-artifact@", map[string]string{"name": "upstream-refresh-candidate", "path": "${{ runner.temp }}/candidate"}
	if checkout {
		action, inputs = "actions/checkout@", map[string]string{"persist-credentials": "false"}
	}
	return strings.HasPrefix(step.Uses, action) && step.Run == "" && len(step.Env) == 0 && maps.Equal(step.With, inputs)
}

// upstreamRefreshAppCredentialRE matches any reference to the steps context or
// to secrets, in any form. Only the mint, presence, and publisher steps may use them.
var upstreamRefreshAppCredentialRE = regexp.MustCompile(`(?i)\bsteps\b|(^|[^.\w])secrets\b`)

const upstreamRefreshPresenceRun = `if [[ -z "${APP_CLIENT_ID}" || -z "${APP_PRIVATE_KEY}" ]]; then
  echo "present=false" >> "${GITHUB_OUTPUT}"
  echo "::notice::The upstream-refresh App credentials are not configured. Publication is skipped. See docs/github-workflows.md."
  exit 0
fi
echo "present=true" >> "${GITHUB_OUTPUT}"`

// upstreamRefreshPresenceGate is the exact condition that gates the publisher
// and each prerequisite on the presence check.
const upstreamRefreshPresenceGate = "steps.secrets.outputs.present == 'true'"

func commandRuns(run, command string) []Invocation { return ShellInvocations(run, command) }

// upstreamRefreshReportIf runs the report job after a failed refresh too, so a
// failed kind turns the run red while the other kind still publishes.
const upstreamRefreshReportIf = "always() && github.ref == 'refs/heads/main'"

const upstreamRefreshReportRun = `if [[ -n "${REFRESH_FAILED}" ]]; then
  echo "::error::Upstream refresh failed for: ${REFRESH_FAILED}. The other kind still publishes."
  exit 1
fi`

var upstreamRefreshReportEnv = map[string]string{"REFRESH_FAILED": "${{ needs.refresh.outputs.failed }}"}

// validateUpstreamRefreshReportJob keeps the report job without authority. It
// holds no token, needs only refresh, and runs only the reviewed step, so it
// can fail the run but cannot write, publish, or delay a publication.
func validateUpstreamRefreshReportJob(path string, report workflowJob) error {
	if len(report.Permissions) != 0 {
		return fmt.Errorf("%s report job must grant no permissions", path)
	}
	if !needsExactly(report.Needs, []string{"refresh"}) {
		return fmt.Errorf("%s report job must need exactly refresh", path)
	}
	if report.If.Kind != yaml.ScalarNode || strings.TrimSpace(report.If.Value) != upstreamRefreshReportIf {
		return fmt.Errorf("%s report job must run only when %s", path, upstreamRefreshReportIf)
	}
	if len(report.Outputs)+len(report.Env) != 0 || report.Defaults.Kind != 0 || len(report.Steps) != 1 {
		return fmt.Errorf("%s report job must be the reviewed report step alone, with no job env, defaults, or outputs", path)
	}
	step := report.Steps[0]
	if step.Uses != "" || len(step.With) != 0 || step.If.Kind != 0 || step.Shell != "" || step.WorkDir != "" || step.ContinueOnError != nil ||
		!maps.Equal(step.Env, upstreamRefreshReportEnv) || strings.TrimSpace(step.Run) != upstreamRefreshReportRun {
		return fmt.Errorf("%s report job must run only the reviewed report step: %q", path, upstreamRefreshReportRun)
	}
	return nil
}

// validateUpstreamRefreshJobs splits the privilege by job. Only publish holds
// the environment and the GitHub App token. No job token may write contents or
// pull requests, because the App token does every write.
func validateUpstreamRefreshJobs(workflowText string) error {
	const path = ".github/workflows/upstream-refresh.yml"
	document, err := decodeWorkflow([]byte(workflowText))
	if err != nil {
		return fmt.Errorf("%s: parse workflow YAML: %w", path, err)
	}
	if len(document.Jobs) != 5 {
		return fmt.Errorf("%s must define exactly the refresh, scope-guard, rederive, publish, and report jobs", path)
	}
	// validateManualPrivilegedWorkflowRef pins the refresh job condition.
	const onCandidate = "github.ref == 'refs/heads/main' && needs.refresh.outputs.candidate == 'true'"
	for _, name := range []string{"refresh", "scope-guard", "rederive", "publish", "report"} {
		job, ok := document.Jobs[name]
		if !ok {
			return fmt.Errorf("%s must define the %s job", path, name)
		}
		want := onCandidate
		if name == "publish" {
			want = upstreamRefreshPublishIf
		}
		if name != "refresh" && name != "report" && (job.If.Kind != yaml.ScalarNode || strings.TrimSpace(job.If.Value) != want) {
			return fmt.Errorf("%s %s job must run only when %s", path, name, want)
		}
		for _, step := range job.Steps {
			if name != "publish" && strings.HasPrefix(step.Uses, "actions/create-github-app-token@") {
				return fmt.Errorf("%s %s job must not mint the GitHub App token", path, name)
			}
			for _, command := range []string{"gh pr create", "gh pr merge", "./scripts/ci/upstream-refresh-publish.sh"} {
				if name != "publish" && len(commandRuns(step.Run, command)) > 0 {
					return fmt.Errorf("%s %s job must not contain %q", path, name, command)
				}
			}
		}
		if job.Container.Kind+job.Services.Kind != 0 || job.RunsOn.Kind != yaml.ScalarNode || job.RunsOn.Value != "ubuntu-latest" {
			return fmt.Errorf("%s %s job must run on ubuntu-latest and must not run in a container or services", path, name)
		}
		if name != "publish" && job.Environment.Name != "" {
			return fmt.Errorf("%s %s job must not bind an environment", path, name)
		}
	}
	refresh := document.Jobs["refresh"]
	// The read scopes let the supersede check read the stops and the checks
	// of an open refresh PR; the App token closes a superseded PR in publish.
	if !maps.Equal(refresh.Permissions, map[string]string{"contents": "read", "issues": "write", "pull-requests": "read", "checks": "read", "statuses": "read"}) {
		return fmt.Errorf("%s refresh job must grant exactly contents: read, issues: write, pull-requests: read, checks: read, statuses: read", path)
	}
	// The provider updater owns the provider pins. A full upstream refresh
	// would put them in the toolchain candidate too, and the two candidates
	// would no longer apply to main alone.
	// ShellInvocations reads no assignment prefix, so match the token-file
	// form the workflow uses as well as the bare command.
	// Each counted invocation is one exact argument vector, so one call cannot
	// stand for two modes. Its step runs only when no PR of that kind is open.
	skipUnlessNoPR := func(kind string) string { return "steps.existing_pr.outputs." + kind + " == ''" }
	const candidateDir = "${RUNNER_TEMP}/upstream-refresh-candidate"
	count := map[string]int{}
	reconcileOutOfOrder := false
	if refresh.Timeout.Kind != yaml.ScalarNode || refresh.Timeout.Value != upstreamRefreshJobTimeout {
		return fmt.Errorf("%s refresh job must set timeout-minutes: %s", path, upstreamRefreshJobTimeout)
	}
	for _, step := range refresh.Steps {
		// The same parser anchors the updaters and each candidate builder,
		// so a comment or an unrun branch cannot stand in for the invocation.
		counted := func(kind string, runs []Invocation, vectors ...[]string) error {
			for _, run := range runs {
				for _, vector := range vectors {
					if !slices.Equal(run.Args, vector) {
						continue
					}
					if step.If.Kind != yaml.ScalarNode || strings.TrimSpace(step.If.Value) != skipUnlessNoPR(kind) {
						return fmt.Errorf("%s refresh job step for the %s candidate must run only when %s", path, kind, skipUnlessNoPR(kind))
					}
					count[kind+" "+strings.Join(vector, " ")]++
				}
			}
			return nil
		}
		builders := ShellInvocations(step.Run, "./scripts/ci/upstream-refresh-candidate.sh")
		// The flag inventory reconcile reads the new pins and edits the tree
		// that the provider candidate captures, so it runs in that step,
		// after the --apply and before the builder.
		reconciles := ShellInvocations(step.Run, "./scripts/ci/upstream-refresh-flag-inventory.sh")
		updaters := ShellInvocations(step.Run, "WORKCELL_GITHUB_API_TOKEN_FILE=${token_file} ./scripts/update-provider-pins.sh")
		if err := errors.Join(
			counted("provider", updaters, []string{"--apply"}, []string{"--check"}),
			counted("provider", builders, []string{"provider", candidateDir}),
			counted("toolchain", builders, []string{"toolchain", candidateDir}),
			counted("provider", reconciles, []string{}),
		); err != nil {
			return err
		}
		if len(reconciles) > 0 && (step.Timeout.Kind != yaml.ScalarNode || step.Timeout.Value != upstreamRefreshProviderStepTimeout) {
			return fmt.Errorf("%s provider_refresh step must set timeout-minutes: %s, below the job's %s", path, upstreamRefreshProviderStepTimeout, upstreamRefreshJobTimeout)
		}
		for _, r := range reconciles {
			reconcileOutOfOrder = reconcileOutOfOrder ||
				!slices.ContainsFunc(updaters, func(u Invocation) bool { return slices.Equal(u.Args, []string{"--apply"}) && u.Position < r.Position }) ||
				!slices.ContainsFunc(builders, func(b Invocation) bool {
					return slices.Equal(b.Args, []string{"provider", candidateDir}) && b.Position > r.Position
				})
		}
		for _, command := range []string{"./scripts/update-upstream-pins.sh", "WORKCELL_GITHUB_API_TOKEN_FILE=${token_file} ./scripts/update-upstream-pins.sh"} {
			runs := ShellInvocations(step.Run, command)
			for _, run := range runs {
				if !slices.Contains(run.Args, "--toolchain-only") {
					return fmt.Errorf("%s refresh job must run ./scripts/update-upstream-pins.sh only with --toolchain-only", path)
				}
			}
			if err := counted("toolchain", runs, []string{"--apply", "--toolchain-only"}, []string{"--check", "--toolchain-only"}); err != nil {
				return err
			}
		}
	}
	if count["toolchain --apply --toolchain-only"] != 1 {
		return fmt.Errorf("%s refresh job must run ./scripts/update-upstream-pins.sh --apply --toolchain-only once", path)
	}
	// "provider " is the flag inventory reconcile, which takes no argument.
	for _, key := range []string{"provider --apply", "provider --check", "toolchain --check --toolchain-only", "provider provider " + candidateDir, "toolchain toolchain " + candidateDir, "provider "} {
		if count[key] != 1 || reconcileOutOfOrder {
			return fmt.Errorf("%s refresh job must run each updater --apply and --check once, run ./scripts/ci/upstream-refresh-flag-inventory.sh once with no argument after the provider --apply and before the provider candidate builder, and build the provider and toolchain candidates once each", path)
		}
	}
	if err := validateUpstreamRefreshReportJob(path, document.Jobs["report"]); err != nil {
		return err
	}
	guard := document.Jobs["scope-guard"]
	if !maps.Equal(guard.Permissions, map[string]string{"contents": "read"}) {
		return fmt.Errorf("%s scope-guard job must run the scope guard with only contents: read", path)
	}
	// The job is exactly the reviewed checkout, the candidate download, and the
	// two guard steps. No other step can replace a script, write a result, or
	// mask a failure, so each guard step outcome is its guard's real exit status.
	if len(guard.Steps) != 4 ||
		!upstreamRefreshReviewedUses(guard.Steps[0], true) || !upstreamRefreshReviewedUses(guard.Steps[1], false) {
		return fmt.Errorf("%s scope-guard job must be the reviewed checkout, candidate download, and guard steps", path)
	}
	for i, want := range []struct{ id, run string }{{"guard", upstreamRefreshScopeGuardRun}, {"toolchain_guard", upstreamRefreshToolchainGuardRun}} {
		if step := guard.Steps[2+i]; step.ID != want.id || step.If.Kind != 0 || step.WorkDir != "" || step.ContinueOnError != true || step.Uses != "" || step.Shell != upstreamRefreshPublishShell || len(step.Env)+len(step.With) != 0 || strings.TrimSpace(step.Run) != want.run {
			return fmt.Errorf("%s scope-guard job must run the scope guard as its only run step: %q", path, want.run)
		}
	}
	if len(guard.Outputs) != 2 || guard.Outputs["result"] != upstreamRefreshScopeGuardResult {
		return fmt.Errorf("%s scope-guard job must export result from the guard step outcome: %q", path, upstreamRefreshScopeGuardResult)
	}
	if guard.Outputs["toolchain"] != upstreamRefreshToolchainGuardResult {
		return fmt.Errorf("%s scope-guard job must export toolchain from the toolchain guard step: %q", path, upstreamRefreshToolchainGuardResult)
	}
	publish := document.Jobs["publish"]
	if !maps.Equal(publish.Permissions, map[string]string{"contents": "read", "issues": "write"}) {
		return fmt.Errorf("%s publish job must grant exactly contents: read, issues: write", path)
	}
	if publish.Environment.Name != "upstream-refresh" {
		return fmt.Errorf("%s publish job must bind the upstream-refresh environment", path)
	}
	if err := validateUpstreamRefreshRederiveJob(path, document.Jobs["rederive"]); err != nil {
		return err
	}
	if !needsExactly(publish.Needs, []string{"refresh", "scope-guard", "rederive"}) {
		return fmt.Errorf("%s publish job must need exactly refresh, scope-guard, and rederive", path)
	}
	if len(publish.Env)+len(guard.Env) != 0 || publish.Defaults.Kind+guard.Defaults.Kind != 0 || !maps.Equal(document.Def.Run, map[string]string{"shell": upstreamRefreshPublishShell}) || len(document.Env) != 0 {
		return fmt.Errorf("%s scope-guard and publish jobs must not inherit workflow or job env, job defaults, or workflow run defaults other than shell: %s (NODE_OPTIONS, BASH_ENV, another shell, or a moved directory would reach the guard or the App token)", path, upstreamRefreshPublishShell)
	}
	appTokenSteps := 0
	publishRuns := 0
	stray, beforePublisher := "", true
	// The publisher's condition reads the presence output, so the presence check
	// runs unconditionally and every prerequisite step precedes the publisher
	// and shares its condition.
	condition := func(step workflowStep) string { return strings.TrimSpace(step.If.Value) }
	publisherCondition, prerequisiteConditions, presenceChecks := "", []string{}, 0
	for _, step := range publish.Steps {
		// Every publisher counts whatever its condition, because GitHub may run
		// it. The count and the gate check below then reject a second one.
		publisher := len(commandRuns(step.Run, "./scripts/ci/upstream-refresh-publish.sh")) > 0
		usesToken := false
		presence := step.ID == "secrets" && step.Uses == "" && step.Shell == upstreamRefreshPublishShell && maps.Equal(step.Env, map[string]string{"APP_CLIENT_ID": upstreamRefreshAppTokenInputs["client-id"], "APP_PRIVATE_KEY": upstreamRefreshAppTokenInputs["private-key"]}) &&
			strings.TrimSpace(step.Run) == strings.TrimSpace(upstreamRefreshPresenceRun)
		for _, group := range []map[string]string{step.Env, step.With, {"name": step.Name, "run": step.Run, "shell": step.Shell, "working-directory": step.WorkDir}} {
			for _, value := range group {
				usesToken = usesToken || !presence && upstreamRefreshAppCredentialRE.MatchString(value)
			}
		}
		mint := strings.HasPrefix(step.Uses, "actions/create-github-app-token@")
		if presence && beforePublisher {
			if step.If.Kind != 0 {
				return fmt.Errorf("%s publish job must check the App credentials unconditionally", path)
			}
			presenceChecks++
		}
		if mint || upstreamRefreshReviewedUses(step, true) || upstreamRefreshReviewedUses(step, false) {
			if !beforePublisher {
				// The publisher would run before the candidate or the App token exists.
				return fmt.Errorf("%s publish job must run the checkout, download, and App token steps before the publish script", path)
			}
			if presenceChecks == 0 {
				// GitHub evaluates the gate before the presence output exists and skips the step.
				return fmt.Errorf("%s publish job must check the App credentials before the checkout, download, and App token steps", path)
			}
			prerequisiteConditions = append(prerequisiteConditions, condition(step))
		}
		if publisher {
			publisherCondition = condition(step)
		}
		// Only reviewed steps may precede the publisher, or they could replace its script.
		if beforePublisher && !(publisher || mint || presence || upstreamRefreshReviewedUses(step, true) || upstreamRefreshReviewedUses(step, false)) {
			stray = "must not run other steps before the publish script"
		}
		if usesToken && !publisher && !mint {
			stray = "must use the App token only in the publish script step"
		}
		beforePublisher = beforePublisher && !publisher
		run := strings.TrimSpace(step.Run)
		if publisher && (step.Shell != upstreamRefreshPublishShell || step.WorkDir != "" || len(step.Env) > 4 || strings.ContainsAny(run, ";&|`\n") || strings.Contains(run, "$(")) {
			return fmt.Errorf("%s publish job step must run only the publish script", path)
		}
		if mint {
			appTokenSteps++
			if step.ID != "app-token" || len(step.Env) != 0 || !maps.Equal(step.With, upstreamRefreshAppTokenInputs) {
				return fmt.Errorf("%s publish job must mint the App token as step app-token from the client-id secret and private-key secret with only contents and pull-requests write", path)
			}
		}
		for _, run := range commandRuns(step.Run, "./scripts/ci/upstream-refresh-publish.sh") {
			publishRuns++
			// A literal guard argument would pass an out-of-scope candidate.
			if len(run.Args) != 5 || run.Args[1] != "${SCOPE_GUARD_RESULT}" {
				return fmt.Errorf("%s publish job must pass \"${SCOPE_GUARD_RESULT}\" as the second publish script argument", path)
			}
			if run.Args[2] != "${TOOLCHAIN_SCOPE_GUARD_RESULT}" {
				return fmt.Errorf("%s publish job must pass \"${TOOLCHAIN_SCOPE_GUARD_RESULT}\" as the third publish script argument", path)
			}
			if run.Args[3] != "${TOOLCHAIN_REDERIVE_RESULT}" {
				return fmt.Errorf("%s publish job must pass \"${TOOLCHAIN_REDERIVE_RESULT}\" as the fourth publish script argument", path)
			}
			if step.Env["SCOPE_GUARD_RESULT"] != "${{ needs.scope-guard.outputs.result }}" {
				return fmt.Errorf("%s publish job must pass the scope-guard result to the publish script", path)
			}
			if step.Env["TOOLCHAIN_SCOPE_GUARD_RESULT"] != "${{ needs.scope-guard.outputs.toolchain }}" {
				return fmt.Errorf("%s publish job must pass the toolchain scope-guard verdict to the publish script", path)
			}
			if step.Env["TOOLCHAIN_REDERIVE_RESULT"] != upstreamRefreshRederiveInput {
				return fmt.Errorf("%s publish job must pass the rederive verdict to the publish script", path)
			}
			// The publisher writes only with the App token minted above.
			if step.Env["GH_TOKEN"] != "${{ steps.app-token.outputs.token }}" {
				return fmt.Errorf("%s publish job must pass the App token as GH_TOKEN to the publish script", path)
			}
		}
	}
	if appTokenSteps != 1 || publishRuns != 1 {
		return fmt.Errorf("%s publish job must mint one App token and run the publish script once", path)
	}
	// Without the gate the token action runs on empty credentials and the
	// skip notice never applies.
	if publisherCondition != upstreamRefreshPresenceGate || presenceChecks != 1 {
		return fmt.Errorf("%s publish job must check the App credentials once before the publish script and run it only when %s", path, upstreamRefreshPresenceGate)
	}
	for _, prerequisite := range prerequisiteConditions {
		if prerequisite != publisherCondition {
			return fmt.Errorf("%s publish job must run the checkout, download, and App token steps under the publish script condition", path)
		}
	}
	if stray != "" {
		return fmt.Errorf("%s publish job %s", path, stray)
	}
	return nil
}

func ValidateHostedControlsWorkflow(workflowText string) error {
	for _, needle := range []string{
		`name: hosted-controls-audit`,
		`run: ./scripts/run-hosted-controls-audit.sh "${GITHUB_REPOSITORY}"`,
		`WORKCELL_HOSTED_CONTROLS_TOKEN: ${{ secrets.WORKCELL_HOSTED_CONTROLS_TOKEN }}`,
		`WORKCELL_HOSTED_CONTROLS_REQUIRED: "1"`,
	} {
		if !strings.Contains(workflowText, needle) {
			return fmt.Errorf(".github/workflows/hosted-controls.yml must contain %q", needle)
		}
	}
	return validateManualPrivilegedWorkflowRef(workflowText, ".github/workflows/hosted-controls.yml", "verify-hosted-controls")
}

func validateManualPrivilegedWorkflowRef(workflowText, workflowPath, jobName string) error {
	root, err := parseWorkflowRoot(workflowText, workflowPath)
	if err != nil {
		return err
	}
	jobs, err := requireWorkflowMapping(root, "jobs", workflowPath+" must define exactly one jobs mapping")
	if err != nil {
		return err
	}
	job, err := requireWorkflowMapping(jobs, jobName, workflowPath+" must define exactly one "+jobName+" job mapping")
	if err != nil {
		return err
	}
	guards := yamlMappingValues(job, "if")
	if len(guards) != 1 || guards[0].Tag != "!!str" || yamlScalarValue(guards[0]) != "github.ref == 'refs/heads/main'" {
		return fmt.Errorf("%s %s job must require github.ref == 'refs/heads/main'", workflowPath, jobName)
	}
	return nil
}

func requireWorkflowMapping(parent *yaml.Node, key, message string) (*yaml.Node, error) {
	values := yamlMappingValues(parent, key)
	if len(values) != 1 || values[0].Kind != yaml.MappingNode {
		return nil, errors.New(message)
	}
	return values[0], nil
}

// readText lives in core.go.
// requireStringSliceTable lives in hostedcontrols.go.
