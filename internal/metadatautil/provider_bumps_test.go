// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package metadatautil

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func writeRegistryMetadata(w http.ResponseWriter, latest string, published map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	metadata := npmRegistryMetadata{
		DistTags: map[string]string{"latest": latest},
		Time:     map[string]string{"created": "2026-01-01T00:00:00Z"},
	}
	for version, publishedAt := range published {
		metadata.Time[version] = publishedAt
	}
	_ = json.NewEncoder(w).Encode(metadata)
}

func TestPlanProviderBumpsSelectsNewestStableVersionsPastCooloff(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.86",
		"ARG CODEX_VERSION=0.117.0-alpha.8",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.34.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {
    "latest": "0.118.0",
    "alpha": "0.119.0-alpha.19"
  },
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "modified": "2026-04-08T04:37:07Z",
    "0.117.0": "2026-03-20T12:00:00Z",
    "0.118.0": "2026-03-31T17:03:18Z",
    "0.119.0-alpha.19": "2026-04-08T04:37:07Z"
  }
}`))
		case "/codex-release/rust-v0.118.0":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "tag_name": "rust-v0.118.0",
  "prerelease": false,
  "assets": [
    {
      "name": "codex-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:9f9c1241d39783384313975723475020dfbe1bd7b023c22b04816168159f8fd7"
    },
    {
      "name": "codex-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b"
    },
    {
      "name": "codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
    },
    {
      "name": "codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
    }
  ]
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {
    "latest": "0.36.0",
    "preview": "0.37.0-preview.2",
    "nightly": "0.36.0-nightly.20260407.1c22c5b37"
  },
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "modified": "2026-04-08T00:00:00Z",
    "0.34.0": "2026-03-17T21:03:34Z",
    "0.36.0": "2026-04-01T20:23:40Z",
    "0.37.0-preview.2": "2026-04-07T19:06:31Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.96", map[string]string{
				"2.1.96": "2026-04-08T03:19:21Z",
				"2.1.94": "2026-04-07T20:58:22Z",
				"2.1.92": "2026-04-03T23:57:51Z",
			})
		case "/claude-release/2.1.96/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.96",
  "buildDate": "2026-04-08T03:19:21Z",
  "platforms": {
    "linux-arm64": {"checksum": "too-new-arm64"},
    "linux-x64": {"checksum": "too-new-amd64"}
  }
}`))
		case "/claude-release/2.1.94/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.94",
  "buildDate": "2026-04-07T20:58:22Z",
  "platforms": {
    "linux-arm64": {"checksum": "still-too-new-arm64"},
    "linux-x64": {"checksum": "still-too-new-amd64"}
  }
}`))
		case "/claude-release/2.1.92/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.92",
  "buildDate": "2026-04-03T23:57:51Z",
  "platforms": {
    "linux-arm64": {"checksum": "08deb3d56477496eb92e624f492e25b123f4527dd5674f71afff58a48eccd953"},
    "linux-x64": {"checksum": "e22324514967ff2d5e9f91f0ee37e4675bf8b6dfec27fafb19cb25cc5b23fcaf"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 8, 10, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}

	if !plan.HasChanges {
		t.Fatal("PlanProviderBumps() should report pending provider changes")
	}
	if got := plan.Providers["codex"].TargetVersion; got != "0.118.0" {
		t.Fatalf("Codex target = %q, want 0.118.0", got)
	}
	if got := plan.Providers["claude"].TargetVersion; got != "2.1.92" {
		t.Fatalf("Claude target = %q, want 2.1.92", got)
	}
	if got := plan.Providers["gemini"].TargetVersion; got != "0.36.0" {
		t.Fatalf("Gemini target = %q, want 0.36.0", got)
	}
	wantCodexChecksums := map[string]string{
		"arm64":                "9f9c1241d39783384313975723475020dfbe1bd7b023c22b04816168159f8fd7",
		"amd64":                "526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b",
		"code_mode_host_arm64": "1111111111111111111111111111111111111111111111111111111111111111",
		"code_mode_host_amd64": "2222222222222222222222222222222222222222222222222222222222222222",
	}
	if got := plan.Providers["codex"].Checksums; !reflect.DeepEqual(got, wantCodexChecksums) {
		t.Fatalf("Codex checksums = %#v, want %#v", got, wantCodexChecksums)
	}
}

func TestPlanProviderBumpsHoldsBackOnlyCodexOnUnclassifiedCLISurface(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	fixturePath := filepath.Join(root, "codex-subcommands.txt")
	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.86\nARG CODEX_VERSION=0.144.1\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.34.0"}}`+"\n")
	mustWriteText(t, policyPath, "version = 1\ncooloff_hours = 72\n[provider.codex]\nchannel = \"stable\"\n[provider.copilot]\nchannel = \"stable\"\n[provider.claude]\nchannel = \"stable\"\n[provider.gemini]\nchannel = \"stable\"\n")
	mustWriteText(t, fixturePath, codexFixtureText("0.144.1", []string{"update", "exec", "e", "app", "cloud", "cloud-tasks", "stdio-to-uds", "help"}))

	// A removed command holds the bump; a new one does not (see below).
	driftedSource := strings.Replace(codexSubcommandSourceFixture, "    /// Update Codex.\n    Update,\n", "", 1)
	sourceSHA := codexGitBlobObjectID([]byte(driftedSource))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			writeRegistryMetadata(w, "0.145.0", map[string]string{"0.144.1": "2026-03-20T00:00:00Z", "0.145.0": "2026-04-01T00:00:00Z"})
		case "/codex-release/rust-v0.145.0":
			_, _ = w.Write([]byte(`{"tag_name":"rust-v0.145.0","prerelease":false,"assets":[
  {"name":"codex-aarch64-unknown-linux-musl.tar.gz","digest":"sha256:1111111111111111111111111111111111111111111111111111111111111111"},
  {"name":"codex-x86_64-unknown-linux-musl.tar.gz","digest":"sha256:2222222222222222222222222222222222222222222222222222222222222222"},
  {"name":"codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz","digest":"sha256:3333333333333333333333333333333333333333333333333333333333333333"},
  {"name":"codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz","digest":"sha256:4444444444444444444444444444444444444444444444444444444444444444"}]}`))
		case "/codex-source/0.145.0":
			_ = json.NewEncoder(w).Encode(githubContentsFile{Type: "file", Encoding: "base64", Content: base64.StdEncoding.EncodeToString([]byte(driftedSource)), SHA: sourceSHA})
		case "/gemini-registry":
			writeRegistryMetadata(w, "0.34.0", map[string]string{"0.34.0": "2026-03-17T00:00:00Z"})
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.92", map[string]string{"2.1.92": "2026-04-03T23:57:51Z"})
		case "/claude-release/2.1.92/manifest.json":
			_, _ = w.Write([]byte(`{"version":"2.1.92","buildDate":"2026-04-03T23:57:51Z","platforms":{
  "linux-arm64":{"checksum":"08deb3d56477496eb92e624f492e25b123f4527dd5674f71afff58a48eccd953"},
  "linux-x64":{"checksum":"e22324514967ff2d5e9f91f0ee37e4675bf8b6dfec27fafb19cb25cc5b23fcaf"}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sources := ProviderBumpSources{
		CodexRegistryURL:           server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt:      server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:          server.URL + "/gemini-registry",
		ClaudeRegistryURL:          server.URL + "/claude-registry",
		ClaudeReleaseRootURL:       server.URL + "/claude-release",
		CodexCLISourceURLFmt:       server.URL + "/codex-source/%s",
		CodexSubcommandFixturePath: fixturePath,
	}
	now := time.Date(2026, time.April, 8, 10, 0, 0, 0, time.UTC)

	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, sources, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	codex := plan.Providers["codex"]
	if codex.Changed || codex.TargetVersion != "0.144.1" || codex.Checksums != nil {
		t.Fatalf("Codex selection = %#v, want held at 0.144.1", codex)
	}
	wantHeld := ProviderBumpSkippedRelease{Version: "0.145.0", PublishedAt: "2026-04-01T00:00:00Z", Reason: "unclassified-cli-surface added=[] removed=[update]"}
	if len(codex.SkippedReleases) != 1 || codex.SkippedReleases[0] != wantHeld {
		t.Fatalf("Codex skipped releases = %#v, want [%#v]", codex.SkippedReleases, wantHeld)
	}
	if claude := plan.Providers["claude"]; !claude.Changed || claude.TargetVersion != "2.1.92" {
		t.Fatalf("Claude selection = %#v, want bump to 2.1.92", claude)
	}
	if !plan.HasChanges {
		t.Fatal("PlanProviderBumps() should still report the Claude change")
	}

	// A new command moves the pin: the updater adds it to the fixture, and
	// the flag reconcile denies it.
	driftedSource = strings.Replace(codexSubcommandSourceFixture, "    Update,\n", "    Update,\n    ZzWorkcellTestNew(ZzWorkcellTestCli),\n", 1)
	sourceSHA = codexGitBlobObjectID([]byte(driftedSource))
	if plan, err = PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, sources, server.Client()); err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	if codex := plan.Providers["codex"]; !codex.Changed || codex.TargetVersion != "0.145.0" || len(codex.SkippedReleases) != 0 {
		t.Fatalf("Codex selection = %#v, want bump to 0.145.0", codex)
	}

	// A provenance failure is not a classification result: it stays fatal.
	sourceSHA = strings.Repeat("0", 40)
	if _, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, sources, server.Client()); err == nil || !strings.Contains(err.Error(), "disagrees with its Git blob SHA") {
		t.Fatalf("PlanProviderBumps() error = %v, want fatal Git blob SHA mismatch", err)
	}
}

func TestSelectCodexStableHonorsMaxVersionAndReportsSkippedRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.128.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.125.0": "2026-04-01T00:00:00Z",
    "0.128.0": "2026-04-10T00:00:00Z"
  }
}`))
		case "/codex-release/rust-v0.125.0":
			http.Error(w, "unchanged current release should not be fetched", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCodexStable("0.125.0", cutoff, "0.125.0", ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCodexStable() error = %v", err)
	}
	if selection.TargetVersion != "0.125.0" {
		t.Fatalf("Codex target = %q, want 0.125.0", selection.TargetVersion)
	}
	if selection.Changed {
		t.Fatal("Codex selection should hold at the configured ceiling")
	}
	if len(selection.SkippedReleases) != 1 {
		t.Fatalf("SkippedReleases length = %d, want 1", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "0.128.0" || !strings.Contains(skipped.Reason, "max_version 0.125.0") {
		t.Fatalf("SkippedReleases[0] = %#v, want 0.128.0 max_version holdback", skipped)
	}
}

func TestSelectCodexStableSkipsMissingMuslReleaseAssetsAndSelectsNextCompatible(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.129.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.125.0": "2026-04-01T00:00:00Z",
    "0.128.0": "2026-04-08T00:00:00Z",
    "0.129.0": "2026-04-09T00:00:00Z"
  }
}`))
		case "/codex-release/rust-v0.129.0":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "tag_name": "rust-v0.129.0",
  "prerelease": false,
  "assets": [
    {
      "name": "codex-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    }
  ]
}`))
		case "/codex-release/rust-v0.128.0":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "tag_name": "rust-v0.128.0",
  "prerelease": false,
  "assets": [
    {
      "name": "codex-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:9f9c1241d39783384313975723475020dfbe1bd7b023c22b04816168159f8fd7"
    },
    {
      "name": "codex-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b"
    },
    {
      "name": "codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
    },
    {
      "name": "codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
    }
  ]
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCodexStable("0.125.0", cutoff, "", ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCodexStable() error = %v", err)
	}
	if selection.TargetVersion != "0.128.0" {
		t.Fatalf("Codex target = %q, want 0.128.0", selection.TargetVersion)
	}
	if !selection.Changed {
		t.Fatal("Codex selection should advance to the next compatible release")
	}
	if got := selection.Checksums["amd64"]; got != "526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b" {
		t.Fatalf("Codex amd64 checksum = %q", got)
	}
	if len(selection.SkippedReleases) != 1 {
		t.Fatalf("SkippedReleases length = %d, want 1", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "0.129.0" || !strings.Contains(skipped.Reason, "missing supported musl Linux release assets") {
		t.Fatalf("SkippedReleases[0] = %#v, want missing musl asset skip", skipped)
	}
}

func TestSelectCodexStableRejectsUnavailableReleaseMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.128.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.125.0": "2026-04-01T00:00:00Z",
    "0.128.0": "2026-04-08T00:00:00Z"
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	_, err := selectCodexStable("0.125.0", cutoff, "", ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
	}, server.Client())
	if err == nil {
		t.Fatal("selectCodexStable() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "unexpected status 404") {
		t.Fatalf("selectCodexStable() error = %v, want release metadata failure", err)
	}
}

func TestSelectCodexStableRejectsMalformedReleaseDigest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.128.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.125.0": "2026-04-01T00:00:00Z",
    "0.128.0": "2026-04-08T00:00:00Z"
  }
}`))
		case "/codex-release/rust-v0.128.0":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "tag_name": "rust-v0.128.0",
  "prerelease": false,
  "assets": [
    {
      "name": "codex-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:not-a-digest"
    },
    {
      "name": "codex-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b"
    },
    {
      "name": "codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz",
      "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
    },
    {
      "name": "codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz",
      "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
    }
  ]
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	_, err := selectCodexStable("0.125.0", cutoff, "", ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
	}, server.Client())
	if err == nil {
		t.Fatal("selectCodexStable() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "invalid musl Linux asset metadata") {
		t.Fatalf("selectCodexStable() error = %v, want malformed digest rejection", err)
	}
}

func TestSelectCopilotStableSkipsPrereleaseAndMissingAssetsThenSelectsCompatible(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.68",
    "prerelease": true,
    "published_at": "2026-04-11T00:00:00Z",
    "assets": []
  },
  {
    "tag_name": "v1.0.67",
    "prerelease": false,
    "published_at": "2026-04-10T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
      }
    ]
  },
  {
    "tag_name": "v1.0.66",
    "prerelease": false,
    "published_at": "2026-04-09T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.66" {
		t.Fatalf("Copilot target = %q, want 1.0.66", selection.TargetVersion)
	}
	if !selection.Changed {
		t.Fatal("Copilot selection should advance to the next compatible release")
	}
	if got := selection.Checksums["arm64"]; got != "2222222222222222222222222222222222222222222222222222222222222222" {
		t.Fatalf("Copilot arm64 checksum = %q", got)
	}
	if got := selection.Checksums["amd64"]; got != "3333333333333333333333333333333333333333333333333333333333333333" {
		t.Fatalf("Copilot amd64 checksum = %q", got)
	}
	if len(selection.SkippedReleases) != 2 {
		t.Fatalf("SkippedReleases length = %d, want 2", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "1.0.68" || !strings.Contains(skipped.Reason, "prerelease") {
		t.Fatalf("SkippedReleases[0] = %#v, want prerelease skip", skipped)
	}
	if skipped := selection.SkippedReleases[1]; skipped.Version != "1.0.67" || !strings.Contains(skipped.Reason, "missing supported Linux release assets") {
		t.Fatalf("SkippedReleases[1] = %#v, want missing asset skip", skipped)
	}
}

func TestSelectCopilotStableRequiresPrefixedGitHubReleaseTag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "1.0.66",
    "prerelease": false,
    "published_at": "2026-04-09T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      }
    ]
  },
  {
    "tag_name": "v1.0.65",
    "prerelease": false,
    "published_at": "2026-04-08T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:4444444444444444444444444444444444444444444444444444444444444444"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:5555555555555555555555555555555555555555555555555555555555555555"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.65" {
		t.Fatalf("Copilot target = %q, want current v-prefixed release", selection.TargetVersion)
	}
	if selection.Changed {
		t.Fatal("Copilot selection should ignore unprefixed GitHub release tags")
	}
	if got := selection.Checksums["amd64"]; got != "" {
		t.Fatalf("Copilot checksum for unchanged current release = %q, want empty", got)
	}
}

func TestSelectCopilotStableFollowsPaginatedReleases(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		if got := r.URL.Query().Get("per_page"); got != "100" {
			t.Errorf("per_page = %q, want 100", got)
			http.Error(w, "bad per_page", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<`+server.URL+`/copilot-releases?per_page=100&page=2>; rel="next"`)
			_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.68",
    "prerelease": true,
    "published_at": "2026-04-11T00:00:00Z",
    "assets": []
  },
  {
    "tag_name": "v1.0.67",
    "prerelease": false,
    "published_at": "2026-04-10T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
      }
    ]
  }
]`))
		case "2":
			_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.66",
    "prerelease": false,
    "published_at": "2026-04-09T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      }
    ]
  }
]`))
		default:
			t.Errorf("unexpected Copilot release page %q", r.URL.Query().Get("page"))
			http.Error(w, "unexpected page", http.StatusNotFound)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.66" {
		t.Fatalf("Copilot target = %q, want 1.0.66", selection.TargetVersion)
	}
	if got := selection.Checksums["amd64"]; got != "3333333333333333333333333333333333333333333333333333333333333333" {
		t.Fatalf("Copilot amd64 checksum = %q", got)
	}
	if len(selection.SkippedReleases) != 2 {
		t.Fatalf("SkippedReleases length = %d, want 2", len(selection.SkippedReleases))
	}
}

func TestFetchCopilotReleasesRejectsCrossOriginNextLink(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Link", `<https://example.invalid/copilot-releases?per_page=100&page=2>; rel="next"`)
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()

	_, err := fetchCopilotReleases(server.Client(), server.URL+"/copilot-releases")
	if err == nil || !strings.Contains(err.Error(), "outside configured origin") {
		t.Fatalf("fetchCopilotReleases() error = %v, want cross-origin next-link rejection", err)
	}
}

func TestFetchCopilotReleasesUsesConfiguredPageSizeForFallbackPagination(t *testing.T) {
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		if got := r.URL.Query().Get("per_page"); got != "2" {
			t.Errorf("per_page = %q, want 2", got)
			http.Error(w, "bad per_page", http.StatusBadRequest)
			return
		}
		pages = append(pages, r.URL.Query().Get("page"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = w.Write([]byte(`[
  {"tag_name": "v1.0.66", "published_at": "2026-04-09T00:00:00Z", "assets": []},
  {"tag_name": "v1.0.65", "published_at": "2026-04-08T00:00:00Z", "assets": []}
]`))
		case "2":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected Copilot release page %q", r.URL.Query().Get("page"))
			http.Error(w, "unexpected page", http.StatusNotFound)
		}
	}))
	defer server.Close()

	releases, err := fetchCopilotReleases(server.Client(), server.URL+"/copilot-releases?per_page=2")
	if err != nil {
		t.Fatalf("fetchCopilotReleases() error = %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("releases length = %d, want 2", len(releases))
	}
	if strings.Join(pages, ",") != "1,2" {
		t.Fatalf("visited pages = %v, want [1 2]", pages)
	}
}

func TestFetchCopilotReleasesUsesStagedGitHubTokenForGitHubAPIOnly(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "github-token")
	if err := os.WriteFile(tokenFile, []byte("provider-bump-fixture-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKCELL_GITHUB_API_TOKEN_FILE", tokenFile)
	t.Setenv("WORKCELL_GITHUB_API_TOKEN", "ignored-env-token")

	var requests []*http.Request
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.Clone(req.Context()))
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("[]")),
			Request:    req,
		}, nil
	})}

	if _, err := fetchCopilotReleases(client, "https://api.github.com/repos/github/copilot-cli/releases"); err != nil {
		t.Fatalf("fetchCopilotReleases() error = %v", err)
	}
	var registry []map[string]any
	if _, err := fetchJSONResponse(client, "https://registry.npmjs.org/@openai%2fcodex", &registry); err != nil {
		t.Fatalf("fetchJSONResponse(non-GitHub) error = %v", err)
	}
	if len(requests) != 2 {
		t.Fatalf("captured requests = %d, want 2", len(requests))
	}

	if got := requests[0].Header.Get("Authorization"); got != "Bearer provider-bump-fixture-token" {
		t.Fatalf("GitHub Authorization header = %q", got)
	}
	if got := requests[0].Header.Get("Accept"); got != "application/vnd.github+json" {
		t.Fatalf("GitHub Accept header = %q", got)
	}
	if got := requests[1].Header.Get("Authorization"); got != "" {
		t.Fatalf("non-GitHub Authorization header = %q, want empty", got)
	}
	if got := requests[1].Header.Get("Accept"); got == "application/vnd.github+json" {
		t.Fatalf("non-GitHub Accept header = %q, want no GitHub media type", got)
	}
}

func TestFetchCopilotReleasesRejectsMultilineGitHubToken(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "github-token")
	if err := os.WriteFile(tokenFile, []byte("first\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKCELL_GITHUB_API_TOKEN_FILE", tokenFile)

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request after multiline token rejection: %s", req.URL)
		return nil, nil
	})}

	_, err := fetchCopilotReleases(client, "https://api.github.com/repos/github/copilot-cli/releases")
	if err == nil || !strings.Contains(err.Error(), "must contain exactly one token line") {
		t.Fatalf("fetchCopilotReleases() error = %v, want multiline token rejection", err)
	}
}

func TestSelectCopilotStableRejectsMalformedReleaseDigest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.66",
    "prerelease": false,
    "published_at": "2026-04-09T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:not-a-digest"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	_, err := selectCopilotStable("1.0.65", cutoff, "", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err == nil {
		t.Fatal("selectCopilotStable() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "invalid Linux asset metadata") {
		t.Fatalf("selectCopilotStable() error = %v, want malformed digest rejection", err)
	}
}

func TestSelectCopilotStableHonorsMaxVersionAndReportsSkippedRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.66",
    "prerelease": false,
    "published_at": "2026-04-09T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "1.0.65", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.65" {
		t.Fatalf("Copilot target = %q, want 1.0.65", selection.TargetVersion)
	}
	if selection.Changed {
		t.Fatal("Copilot selection should hold at the configured ceiling")
	}
	if len(selection.SkippedReleases) != 1 {
		t.Fatalf("SkippedReleases length = %d, want 1", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "1.0.66" || !strings.Contains(skipped.Reason, "max_version 1.0.65") {
		t.Fatalf("SkippedReleases[0] = %#v, want max_version holdback", skipped)
	}
}

func TestSelectCopilotStableIgnoresMalformedPublishTimesForSkippedReleases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.68",
    "prerelease": true,
    "published_at": "not-a-time",
    "assets": []
  },
  {
    "tag_name": "v1.0.67",
    "prerelease": false,
    "published_at": "also-not-a-time",
    "assets": []
  },
  {
    "tag_name": "v1.0.65",
    "prerelease": false,
    "published_at": "2026-04-08T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:4444444444444444444444444444444444444444444444444444444444444444"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:5555555555555555555555555555555555555555555555555555555555555555"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 12, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "1.0.65", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.65" {
		t.Fatalf("Copilot target = %q, want 1.0.65", selection.TargetVersion)
	}
	if len(selection.SkippedReleases) != 2 {
		t.Fatalf("SkippedReleases length = %d, want 2", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "1.0.68" || !strings.Contains(skipped.Reason, "prerelease") {
		t.Fatalf("SkippedReleases[0] = %#v, want prerelease skip", skipped)
	}
	if skipped := selection.SkippedReleases[1]; skipped.Version != "1.0.67" || !strings.Contains(skipped.Reason, "max_version 1.0.65") {
		t.Fatalf("SkippedReleases[1] = %#v, want max_version skip", skipped)
	}
}

func TestSelectCopilotStableReportsCoolOffSkippedStableRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/copilot-releases" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
  {
    "tag_name": "v1.0.67",
    "prerelease": false,
    "published_at": "2026-04-10T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:1111111111111111111111111111111111111111111111111111111111111111"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:2222222222222222222222222222222222222222222222222222222222222222"
      }
    ]
  },
  {
    "tag_name": "v1.0.66",
    "prerelease": false,
    "published_at": "2026-04-08T00:00:00Z",
    "assets": [
      {
        "name": "copilot-linux-arm64.tar.gz",
        "digest": "sha256:3333333333333333333333333333333333333333333333333333333333333333"
      },
      {
        "name": "copilot-linux-x64.tar.gz",
        "digest": "sha256:4444444444444444444444444444444444444444444444444444444444444444"
      }
    ]
  }
]`))
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 9, 0, 0, 0, 0, time.UTC)
	selection, err := selectCopilotStable("1.0.65", cutoff, "", ProviderBumpSources{
		CopilotReleaseAPIURL: server.URL + "/copilot-releases",
	}, server.Client())
	if err != nil {
		t.Fatalf("selectCopilotStable() error = %v", err)
	}
	if selection.TargetVersion != "1.0.66" {
		t.Fatalf("Copilot target = %q, want 1.0.66", selection.TargetVersion)
	}
	if len(selection.SkippedReleases) != 1 {
		t.Fatalf("SkippedReleases length = %d, want 1", len(selection.SkippedReleases))
	}
	if skipped := selection.SkippedReleases[0]; skipped.Version != "1.0.67" || !strings.Contains(skipped.Reason, "cool-off") {
		t.Fatalf("SkippedReleases[0] = %#v, want cool-off skip", skipped)
	}
}

func TestCheckProviderBumpPolicyRejectsPrereleaseCodexPin(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.92\nARG CODEX_VERSION=0.118.0-alpha.1\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("CheckProviderBumpPolicy() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "stable Codex pin") {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}

func TestCheckProviderBumpPolicyRejectsCodexVersionAboveConfiguredCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.92\nARG CODEX_VERSION=0.128.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		`max_version = "0.125.0"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("CheckProviderBumpPolicy() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires Codex <= 0.125.0") {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}

func TestCheckProviderBumpPolicyRejectsClaudeVersionAboveConfiguredCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.107\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("CheckProviderBumpPolicy() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires Claude <= 2.1.104") {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}

func TestCheckProviderBumpPolicyAllowsApprovedClaudeVersion(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.108\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.108"`,
		`approved_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	if err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath); err != nil {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}

func TestCheckProviderBumpPolicyRejectsClaudeApprovedVersionAboveConfiguredCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.104\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		`approved_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("CheckProviderBumpPolicy() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires provider.claude.approved_version <= 2.1.104") {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}

func TestCheckProviderBumpPolicyRejectsUnstableClaudePinWithCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.104-beta\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	err := CheckProviderBumpPolicy(policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("CheckProviderBumpPolicy() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires a stable Claude pin") {
		t.Fatalf("CheckProviderBumpPolicy() error = %v", err)
	}
}
func TestPlanProviderBumpsHonorsClaudeMaxVersion(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.100",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.107", map[string]string{
				"2.1.107": "2026-04-14T00:00:00Z",
				"2.1.105": "2026-04-13T00:00:00Z",
				"2.1.104": "2026-04-12T01:53:39Z",
			})
		case "/claude-release/2.1.104/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.104",
  "buildDate": "2026-04-12T01:53:39Z",
  "platforms": {
    "linux-arm64": {"checksum": "f0a79ec304334503a563c6d4618b0ea1fcbbe477a047dd3955e2078a3c5559c1"},
    "linux-x64": {"checksum": "f5fe84d4b8a5a322b83a8ae63ac117adb143d2a9a0bfd73a201a5201d6423869"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 16, 23, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	if got := plan.Providers["claude"].TargetVersion; got != "2.1.104" {
		t.Fatalf("Claude target = %q, want 2.1.104", got)
	}
	if got := plan.Providers["claude"].Checksums["arm64"]; got != "f0a79ec304334503a563c6d4618b0ea1fcbbe477a047dd3955e2078a3c5559c1" {
		t.Fatalf("Claude arm64 checksum = %q", got)
	}
}

func TestPlanProviderBumpsAllowsApprovedClaudeVersionPastCooloff(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.104",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.108"`,
		`approved_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.108", map[string]string{
				"2.1.108": "2026-04-17T22:00:00Z",
				"2.1.107": "2026-04-17T00:00:00Z",
				"2.1.104": "2026-04-12T01:53:39Z",
			})
		case "/claude-release/2.1.108/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.108",
  "buildDate": "2026-04-17T22:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "108arm64108arm64108arm64108arm64108arm64108arm64108arm64108arm64"},
    "linux-x64": {"checksum": "108amd64108amd64108amd64108amd64108amd64108amd64108amd64108amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 17, 23, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	if got := plan.Providers["claude"].TargetVersion; got != "2.1.108" {
		t.Fatalf("Claude target = %q, want 2.1.108", got)
	}
	if got := plan.Providers["claude"].Checksums["arm64"]; got != "108arm64108arm64108arm64108arm64108arm64108arm64108arm64108arm64" {
		t.Fatalf("Claude arm64 checksum = %q", got)
	}
}

func TestPlanProviderBumpsIgnoresOlderApprovedClaudeVersionOnceCurrentRuntimeIsNewer(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.109",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.110"`,
		`approved_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.110", map[string]string{
				"2.1.110": "2026-04-17T16:00:00Z",
				"2.1.109": "2026-04-17T00:00:00Z",
				"2.1.108": "2026-04-16T00:00:00Z",
			})
		case "/claude-release/2.1.110/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.110",
  "buildDate": "2026-04-17T16:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "110arm64110arm64110arm64110arm64110arm64110arm64110arm64110arm64"},
    "linux-x64": {"checksum": "110amd64110amd64110amd64110amd64110amd64110amd64110amd64110amd64"}
  }
}`))
		case "/claude-release/2.1.109/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.109",
  "buildDate": "2026-04-17T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "109arm64109arm64109arm64109arm64109arm64109arm64109arm64109arm64"},
    "linux-x64": {"checksum": "109amd64109amd64109amd64109amd64109amd64109amd64109amd64109amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 18, 5, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	if got := plan.Providers["claude"].TargetVersion; got != "2.1.110" {
		t.Fatalf("Claude target = %q, want 2.1.110", got)
	}
	if !plan.Providers["claude"].Changed {
		t.Fatal("Claude plan should continue to advance once a newer stable version has cleared the cool-off window")
	}
}

func TestPlanProviderBumpsDoesNotDowngradeWhenCurrentClaudeVersionIsStillCoolingOff(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.108",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.108"`,
		`approved_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.108", map[string]string{
				"2.1.108": "2026-04-18T00:30:00Z",
				"2.1.107": "2026-04-17T00:00:00Z",
			})
		case "/claude-release/2.1.108/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.108",
  "buildDate": "2026-04-18T00:30:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "108arm64108arm64108arm64108arm64108arm64108arm64108arm64108arm64"},
    "linux-x64": {"checksum": "108amd64108amd64108amd64108amd64108amd64108amd64108amd64108amd64"}
  }
}`))
		case "/npm/opencode-ai":
			writeRegistryMetadata(w, "1.2.0", map[string]string{"1.2.0": "2026-04-10T00:00:00Z", "1.1.0": "2026-04-01T00:00:00Z"})
		case "/claude-release/2.1.107/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.107",
  "buildDate": "2026-04-17T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "107arm64107arm64107arm64107arm64107arm64107arm64107arm64107arm64"},
    "linux-x64": {"checksum": "107amd64107amd64107amd64107amd64107amd64107amd64107amd64107amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 18, 5, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
	if got := plan.Providers["claude"].TargetVersion; got != "2.1.108" {
		t.Fatalf("Claude target = %q, want 2.1.108", got)
	}
	if plan.Providers["claude"].Changed {
		t.Fatal("Claude plan should keep the current version while it is still inside the reviewed cool-off window")
	}
	if plan.HasChanges || plan.Uncertified != nil {
		t.Fatalf("plan without uncertified pins = %#v, want no changes", plan)
	}

	// A cooled release of an uncertified npm pin alone makes the plan change,
	// so the pre-commit pin check covers the uncertified packages too.
	uncertifiedPath := filepath.Join(root, "uncertified-package.json")
	mustWriteText(t, uncertifiedPath, `{"dependencies":{"opencode-ai":"1.1.0"}}`+"\n")
	plan, err = PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:           server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt:      server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:          server.URL + "/gemini-registry",
		ClaudeRegistryURL:          server.URL + "/claude-registry",
		ClaudeReleaseRootURL:       server.URL + "/claude-release",
		UncertifiedPackageJSONPath: uncertifiedPath,
		NPMRegistryURL:             server.URL + "/npm",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps(uncertified) error = %v", err)
	}
	if got := plan.Uncertified["opencode-ai"]; !plan.HasChanges || got.TargetVersion != "1.2.0" || !got.Changed {
		t.Fatalf("plan with a cooled uncertified release = %#v, want has_changes and opencode-ai 1.2.0", plan)
	}
}

func TestSelectClaudeStableUsesLaterRegistryPublicationForCooloff(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.222", map[string]string{
				"2.1.222": "2026-08-04T20:37:17Z",
				"2.1.221": "2026-08-03T20:00:00Z",
			})
		case "/claude-release/2.1.222/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.222",
  "buildDate": "2026-08-04T01:46:04Z",
  "platforms": {
    "linux-arm64": {"checksum": "222-arm64"},
    "linux-x64": {"checksum": "222-amd64"}
  }
}`))
		case "/claude-release/2.1.221/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.221",
  "buildDate": "2026-08-03T19:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "221-arm64"},
    "linux-x64": {"checksum": "221-amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	sources := ProviderBumpSources{
		ClaudeRegistryURL:    server.URL + "/claude-registry",
		ClaudeReleaseRootURL: server.URL + "/claude-release",
	}
	selection, err := selectClaudeStable(
		"2.1.221",
		time.Date(2026, time.August, 4, 11, 48, 0, 0, time.UTC),
		"",
		"",
		sources,
		server.Client(),
	)
	if err != nil {
		t.Fatalf("selectClaudeStable() during registry cool-off error = %v", err)
	}
	if selection.TargetVersion != "2.1.221" || selection.Changed {
		t.Fatalf("Claude selection during registry cool-off = %#v, want current version", selection)
	}

	selection, err = selectClaudeStable(
		"2.1.221",
		time.Date(2026, time.August, 4, 21, 0, 0, 0, time.UTC),
		"",
		"",
		sources,
		server.Client(),
	)
	if err != nil {
		t.Fatalf("selectClaudeStable() after registry cool-off error = %v", err)
	}
	if selection.TargetVersion != "2.1.222" || !selection.Changed {
		t.Fatalf("Claude selection after registry cool-off = %#v, want 2.1.222", selection)
	}
	if selection.PublishedAt != "2026-08-04T20:37:17Z" {
		t.Fatalf("Claude PublishedAt = %q, want later registry publication", selection.PublishedAt)
	}
}

func TestPlanProviderBumpsRejectsCurrentClaudeVersionAboveMaxVersion(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.109",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.108", map[string]string{
				"2.1.108": "2026-04-17T00:00:00Z",
				"2.1.107": "2026-04-16T00:00:00Z",
			})
		case "/claude-release/2.1.108/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.108",
  "buildDate": "2026-04-17T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "108arm64108arm64108arm64108arm64108arm64108arm64108arm64108arm64"},
    "linux-x64": {"checksum": "108amd64108amd64108amd64108amd64108amd64108amd64108amd64108amd64"}
  }
}`))
		case "/claude-release/2.1.107/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.107",
  "buildDate": "2026-04-16T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "107arm64107arm64107arm64107arm64107arm64107arm64107arm64107arm64"},
    "linux-x64": {"checksum": "107amd64107amd64107amd64107amd64107amd64107amd64107amd64107amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 18, 5, 0, 0, 0, time.UTC)
	_, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err == nil {
		t.Fatal("PlanProviderBumps() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "current Claude version 2.1.109 exceeds provider.claude.max_version 2.1.108") {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
}

func TestPlanProviderBumpsRejectsMissingCurrentClaudeVersionFromRegistry(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.108",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN true",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.108"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.118.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.118.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T00:00:00Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.107", map[string]string{
				"2.1.107": "2026-04-16T00:00:00Z",
			})
		case "/claude-release/2.1.107/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.107",
  "buildDate": "2026-04-16T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "107arm64107arm64107arm64107arm64107arm64107arm64107arm64107arm64"},
    "linux-x64": {"checksum": "107amd64107amd64107amd64107amd64107amd64107amd64107amd64107amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 18, 5, 0, 0, 0, time.UTC)
	_, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err == nil {
		t.Fatal("PlanProviderBumps() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "current Claude version 2.1.108 is not present in the registry metadata") {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}
}

func TestSelectClaudeStableFailsClosedWhenRegistryCandidateLacksManifest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.109", map[string]string{
				"2.1.109": "2026-04-18T00:00:00Z",
				"2.1.108": "2026-04-17T00:00:00Z",
			})
		case "/claude-release/2.1.109/manifest.json":
			http.NotFound(w, r)
		case "/claude-release/2.1.108/manifest.json":
			t.Fatal("selectClaudeStable should fail closed instead of falling back past a missing newer Claude manifest")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 19, 0, 0, 0, 0, time.UTC)
	_, err := selectClaudeStable("2.1.107", cutoff, "", "", ProviderBumpSources{
		ClaudeRegistryURL:    server.URL + "/claude-registry",
		ClaudeReleaseRootURL: server.URL + "/claude-release",
	}, server.Client())
	if err == nil {
		t.Fatal("selectClaudeStable() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "/claude-release/2.1.109/manifest.json") ||
		!strings.Contains(err.Error(), "unexpected status 404") {
		t.Fatalf("selectClaudeStable() error = %v", err)
	}
}

func TestSelectClaudeStableFailsClosedWhenManifestVersionDiffersFromRegistryCandidate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.109", map[string]string{
				"2.1.109": "2026-04-18T00:00:00Z",
			})
		case "/claude-release/2.1.109/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.108",
  "buildDate": "2026-04-18T00:00:00Z",
  "platforms": {
    "linux-arm64": {"checksum": "109arm64109arm64109arm64109arm64109arm64109arm64109arm64109arm64"},
    "linux-x64": {"checksum": "109amd64109amd64109amd64109amd64109amd64109amd64109amd64109amd64"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	cutoff := time.Date(2026, time.April, 19, 0, 0, 0, 0, time.UTC)
	_, err := selectClaudeStable("2.1.107", cutoff, "", "", ProviderBumpSources{
		ClaudeRegistryURL:    server.URL + "/claude-registry",
		ClaudeReleaseRootURL: server.URL + "/claude-release",
	}, server.Client())
	if err == nil {
		t.Fatal("selectClaudeStable() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), `claude manifest for 2.1.109 reports version "2.1.108"`) {
		t.Fatalf("selectClaudeStable() error = %v", err)
	}
}

func TestApplyProviderBumpPlanRejectsUnstableClaudeTargetVersion(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	planPath := filepath.Join(root, "plan.json")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.104\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	plan := ProviderBumpPlan{
		Providers: map[string]ProviderBumpSelection{
			"claude": {
				TargetVersion: "2.1.104-beta",
				Checksums: map[string]string{
					"arm64": "99376866bf7ec367142d3be548c17184a79f30a97318441ee9a00f78e51246e7",
					"amd64": "5d4df970040b0f83aac434ae540b409126a4778a379e8c9b4c793560e3bfa060",
				},
			},
			"codex": {
				TargetVersion: "0.118.0",
			},
			"copilot": {
				TargetVersion: "1.0.65",
			},
			"gemini": {
				TargetVersion: "0.36.0",
			},
		},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	err = ApplyProviderBumpPlan(planPath, policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("ApplyProviderBumpPlan() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "contains a non-stable Claude target version") {
		t.Fatalf("ApplyProviderBumpPlan() error = %v", err)
	}
}
func TestPlanProviderBumpsRespectsCurrentRegistryLatestTrack(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.92\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	var codexReleaseRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/codex-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {
    "latest": "0.118.0",
    "alpha": "0.119.0-alpha.19"
  },
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "modified": "2026-04-08T04:37:07Z",
    "0.118.0": "2026-03-31T17:03:18Z",
  "0.119.0": "2026-04-02T17:03:18Z",
  "0.119.0-alpha.19": "2026-04-08T04:37:07Z"
  }
}`))
		case "/codex-release/rust-v0.118.0":
			codexReleaseRequests.Add(1)
			http.Error(w, "unexpected Codex release metadata request for unchanged stable pin", http.StatusInternalServerError)
		case "/gemini-registry":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "dist-tags": {"latest": "0.36.0"},
  "time": {
    "created": "2026-01-01T00:00:00Z",
    "0.36.0": "2026-04-01T20:23:40Z"
  }
}`))
		case "/claude-registry":
			writeRegistryMetadata(w, "2.1.92", map[string]string{
				"2.1.92": "2026-04-03T23:57:51Z",
			})
		case "/claude-release/2.1.92/manifest.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
  "version": "2.1.92",
  "buildDate": "2026-04-03T23:57:51Z",
  "platforms": {
    "linux-arm64": {"checksum": "08deb3d56477496eb92e624f492e25b123f4527dd5674f71afff58a48eccd953"},
    "linux-x64": {"checksum": "e22324514967ff2d5e9f91f0ee37e4675bf8b6dfec27fafb19cb25cc5b23fcaf"}
  }
}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	now := time.Date(2026, time.April, 8, 10, 0, 0, 0, time.UTC)
	plan, err := PlanProviderBumps(policyPath, dockerfilePath, packageJSONPath, now, ProviderBumpSources{
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		ClaudeRegistryURL:     server.URL + "/claude-registry",
		ClaudeReleaseRootURL:  server.URL + "/claude-release",
	}, server.Client())
	if err != nil {
		t.Fatalf("PlanProviderBumps() error = %v", err)
	}

	if plan.Providers["codex"].TargetVersion != "0.118.0" {
		t.Fatalf("Codex target = %q, want 0.118.0", plan.Providers["codex"].TargetVersion)
	}
	if plan.Providers["codex"].Changed {
		t.Fatal("Codex plan should not propose a version newer than dist-tags.latest")
	}
	if got := codexReleaseRequests.Load(); got != 0 {
		t.Fatalf("Codex release API was queried %d time(s) for an unchanged stable pin", got)
	}
}

func TestFetchJSONAddsUserAgentHeader(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != providerBumpUserAgent {
			t.Fatalf("User-Agent = %q, want %q", got, providerBumpUserAgent)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	var decoded map[string]bool
	if err := fetchJSON(server.Client(), server.URL, &decoded); err != nil {
		t.Fatalf("fetchJSON() error = %v", err)
	}
	if !decoded["ok"] {
		t.Fatalf("fetchJSON() decoded = %#v", decoded)
	}
}

func TestApplyProviderBumpPlanRewritesPinnedVersions(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	planPath := filepath.Join(root, "plan.json")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.86",
		"ARG CODEX_VERSION=0.117.0-alpha.8",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN case \"${TARGET_ARCH}\" in \\",
		"  arm64) \\",
		"    CLAUDE_PLATFORM=\"linux-arm64\"; \\",
		"    CLAUDE_SHA256=\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"; \\",
		"    ;;",
		"  amd64) \\",
		"    CLAUDE_PLATFORM=\"linux-x64\"; \\",
		"    CLAUDE_SHA256=\"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb\"; \\",
		"    ;;",
		"esac",
		"RUN case \"${TARGET_ARCH}\" in \\",
		"  arm64) \\",
		"    CODEX_ARCH=\"aarch64-unknown-linux-musl\"; \\",
		"    CODEX_SHA256=\"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc\"; \\",
		"    CODEX_CODE_MODE_HOST_SHA256=\"3333333333333333333333333333333333333333333333333333333333333333\"; \\",
		"    ;;",
		"  amd64) \\",
		"    CODEX_ARCH=\"x86_64-unknown-linux-musl\"; \\",
		"    CODEX_SHA256=\"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd\"; \\",
		"    CODEX_CODE_MODE_HOST_SHA256=\"4444444444444444444444444444444444444444444444444444444444444444\"; \\",
		"    ;;",
		"esac",
		"RUN case \"${TARGET_ARCH}\" in \\",
		"  arm64) \\",
		"    COPILOT_PLATFORM=\"linux-arm64\"; \\",
		"    COPILOT_SHA256=\"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee\"; \\",
		"    ;;",
		"  amd64) \\",
		"    COPILOT_PLATFORM=\"linux-x64\"; \\",
		"    COPILOT_SHA256=\"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff\"; \\",
		"    ;;",
		"esac",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, "{\n  \"dependencies\": {\n    \"@google/gemini-cli\": \"0.34.0\"\n  }\n}\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 72",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	plan := ProviderBumpPlan{
		Providers: map[string]ProviderBumpSelection{
			"claude": {
				TargetVersion: "2.1.92",
				Checksums: map[string]string{
					"arm64": "08deb3d56477496eb92e624f492e25b123f4527dd5674f71afff58a48eccd953",
					"amd64": "e22324514967ff2d5e9f91f0ee37e4675bf8b6dfec27fafb19cb25cc5b23fcaf",
				},
			},
			"codex": {
				TargetVersion: "0.118.0",
				Checksums: map[string]string{
					"arm64":                "9f9c1241d39783384313975723475020dfbe1bd7b023c22b04816168159f8fd7",
					"amd64":                "526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b",
					"code_mode_host_arm64": "3333333333333333333333333333333333333333333333333333333333333333",
					"code_mode_host_amd64": "4444444444444444444444444444444444444444444444444444444444444444",
				},
			},
			"copilot": {
				TargetVersion: "1.0.66",
				Checksums: map[string]string{
					"arm64": "1111111111111111111111111111111111111111111111111111111111111111",
					"amd64": "2222222222222222222222222222222222222222222222222222222222222222",
				},
			},
			"gemini": {
				TargetVersion: "0.36.0",
			},
		},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := ApplyProviderBumpPlan(planPath, policyPath, dockerfilePath, packageJSONPath); err != nil {
		t.Fatalf("ApplyProviderBumpPlan() error = %v", err)
	}

	updatedDockerfile, err := os.ReadFile(dockerfilePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedDockerfile), "ARG CLAUDE_VERSION=2.1.92") {
		t.Fatalf("Dockerfile was not updated with Claude target version:\n%s", updatedDockerfile)
	}
	if !strings.Contains(string(updatedDockerfile), "ARG CODEX_VERSION=0.118.0") {
		t.Fatalf("Dockerfile was not updated with Codex target version:\n%s", updatedDockerfile)
	}
	if !strings.Contains(string(updatedDockerfile), "ARG COPILOT_VERSION=1.0.66") {
		t.Fatalf("Dockerfile was not updated with Copilot target version:\n%s", updatedDockerfile)
	}
	if !strings.Contains(string(updatedDockerfile), `CLAUDE_SHA256="08deb3d56477496eb92e624f492e25b123f4527dd5674f71afff58a48eccd953"`) {
		t.Fatalf("Dockerfile was not updated with Claude arm64 checksum:\n%s", updatedDockerfile)
	}
	wantCodexChecksums := "" +
		`CODEX_SHA256="526b0d64ecf3d11c89d1d476deff3002ff2c2f728ef6f8f874f8d1a9d92e6e6b"; \` + "\n" +
		`    CODEX_CODE_MODE_HOST_SHA256="4444444444444444444444444444444444444444444444444444444444444444"; \`
	if !strings.Contains(string(updatedDockerfile), wantCodexChecksums) {
		t.Fatalf("Dockerfile was not updated with Codex amd64 checksums:\n%s", updatedDockerfile)
	}
	if !strings.Contains(string(updatedDockerfile), `COPILOT_SHA256="2222222222222222222222222222222222222222222222222222222222222222"`) {
		t.Fatalf("Dockerfile was not updated with Copilot amd64 checksum:\n%s", updatedDockerfile)
	}

	updatedPackageJSON, err := os.ReadFile(packageJSONPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updatedPackageJSON), `"@google/gemini-cli": "0.36.0"`) {
		t.Fatalf("package.json was not updated with Gemini target version:\n%s", updatedPackageJSON)
	}
}

func TestApplyProviderBumpPlanRejectsCopilotVersionChangeWithoutChecksums(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	planPath := filepath.Join(root, "plan.json")

	mustWriteText(t, dockerfilePath, strings.Join([]string{
		"ARG CLAUDE_VERSION=2.1.104",
		"ARG CODEX_VERSION=0.118.0",
		"ARG COPILOT_VERSION=1.0.65",
		"RUN case \"${TARGET_ARCH}\" in \\",
		"  arm64) \\",
		"    COPILOT_PLATFORM=\"linux-arm64\"; \\",
		"    COPILOT_SHA256=\"eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee\"; \\",
		"    ;;",
		"  amd64) \\",
		"    COPILOT_PLATFORM=\"linux-x64\"; \\",
		"    COPILOT_SHA256=\"ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff\"; \\",
		"    ;;",
		"esac",
	}, "\n")+"\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	plan := ProviderBumpPlan{
		Providers: map[string]ProviderBumpSelection{
			"claude": {
				TargetVersion: "2.1.104",
			},
			"codex": {
				TargetVersion: "0.118.0",
			},
			"copilot": {
				TargetVersion: "1.0.66",
			},
			"gemini": {
				TargetVersion: "0.36.0",
			},
		},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	err = ApplyProviderBumpPlan(planPath, policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("ApplyProviderBumpPlan() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "provider copilot target version 1.0.66 requires a valid arm64 sha256 checksum") {
		t.Fatalf("ApplyProviderBumpPlan() error = %v", err)
	}
}

func TestApplyProviderBumpPlanRejectsClaudeTargetAboveConfiguredCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	planPath := filepath.Join(root, "plan.json")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.104\nARG CODEX_VERSION=0.118.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		`max_version = "2.1.104"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	plan := ProviderBumpPlan{
		Providers: map[string]ProviderBumpSelection{
			"claude": {
				TargetVersion: "2.1.111",
				Checksums: map[string]string{
					"arm64": "99376866bf7ec367142d3be548c17184a79f30a97318441ee9a00f78e51246e7",
					"amd64": "5d4df970040b0f83aac434ae540b409126a4778a379e8c9b4c793560e3bfa060",
				},
			},
			"codex": {
				TargetVersion: "0.118.0",
			},
			"copilot": {
				TargetVersion: "1.0.65",
			},
			"gemini": {
				TargetVersion: "0.36.0",
			},
		},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	err = ApplyProviderBumpPlan(planPath, policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("ApplyProviderBumpPlan() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires Claude <= 2.1.104") {
		t.Fatalf("ApplyProviderBumpPlan() error = %v", err)
	}
}

func TestApplyProviderBumpPlanRejectsCodexTargetAboveConfiguredCeiling(t *testing.T) {
	root := t.TempDir()
	dockerfilePath := filepath.Join(root, "Dockerfile")
	packageJSONPath := filepath.Join(root, "package.json")
	policyPath := filepath.Join(root, "provider-bumps.toml")
	planPath := filepath.Join(root, "plan.json")

	mustWriteText(t, dockerfilePath, "ARG CLAUDE_VERSION=2.1.104\nARG CODEX_VERSION=0.125.0\nARG COPILOT_VERSION=1.0.65\n")
	mustWriteText(t, packageJSONPath, `{"dependencies":{"@google/gemini-cli":"0.36.0"}}`+"\n")
	mustWriteText(t, policyPath, strings.Join([]string{
		"version = 1",
		"cooloff_hours = 12",
		"",
		"[provider.codex]",
		`channel = "stable"`,
		`max_version = "0.125.0"`,
		"",
		"[provider.copilot]",
		`channel = "stable"`,
		"",
		"[provider.claude]",
		`channel = "stable"`,
		"",
		"[provider.gemini]",
		`channel = "stable"`,
	}, "\n")+"\n")

	plan := ProviderBumpPlan{
		Providers: map[string]ProviderBumpSelection{
			"claude": {
				TargetVersion: "2.1.104",
			},
			"codex": {
				TargetVersion: "0.128.0",
			},
			"copilot": {
				TargetVersion: "1.0.65",
			},
			"gemini": {
				TargetVersion: "0.36.0",
			},
		},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}

	err = ApplyProviderBumpPlan(planPath, policyPath, dockerfilePath, packageJSONPath)
	if err == nil {
		t.Fatal("ApplyProviderBumpPlan() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "requires Codex <= 0.125.0") {
		t.Fatalf("ApplyProviderBumpPlan() error = %v", err)
	}
}

func mustWriteText(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", path, err)
	}
}

func holdCodexWithFixturePath(t *testing.T, fixturePath string) error {
	t.Helper()
	sources := ProviderBumpSources{CodexCLISourceURLFmt: "http://codex.test/%s", CodexSubcommandFixturePath: fixturePath}
	source := []byte(codexSubcommandSourceFixture)
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body, _ := json.Marshal(githubContentsFile{Type: "file", Encoding: "base64", Content: base64.StdEncoding.EncodeToString(source), SHA: codexGitBlobObjectID(source)})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}}, nil
	})}
	_, err := holdCodexOnUnclassifiedCLISurface(ProviderBumpSelection{TargetVersion: "0.145.0"}, sources, client)
	return err
}

func TestHoldCodexRejectsSymlinkedFixture(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real.txt")
	link := filepath.Join(root, "codex-subcommands.txt")
	mustWriteText(t, real, codexFixtureText("0.144.1", []string{"update"}))
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if err := holdCodexWithFixturePath(t, link); err == nil || !strings.Contains(err.Error(), "read Codex subcommand fixture") {
		t.Fatalf("error = %v, want symlink rejection", err)
	}
}

func TestHoldCodexRejectsSymlinkedFixtureParent(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWriteText(t, filepath.Join(realDir, "codex-subcommands.txt"), codexFixtureText("0.144.1", []string{"update"}))
	linkDir := filepath.Join(root, "fixtures")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := holdCodexWithFixturePath(t, filepath.Join(linkDir, "codex-subcommands.txt")); err == nil || !strings.Contains(err.Error(), "read Codex subcommand fixture") {
		t.Fatalf("error = %v, want parent symlink rejection", err)
	}
}

// A pin adopted under a shorter cool-off must hold, not move back to the
// newest cooled-off release, when the cool-off grows (12 h -> 48 h).
func TestProviderResolversNeverDowngradeBelowCurrentPin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gemini-registry":
			writeRegistryMetadata(w, "0.62.0", map[string]string{
				"0.62.0": "2026-09-30T00:00:00Z",
				"0.61.0": "2026-09-20T00:00:00Z",
			})
		case "/codex-registry":
			writeRegistryMetadata(w, "0.158.0", map[string]string{
				"0.158.0": "2026-09-30T00:00:00Z",
				"0.157.0": "2026-09-20T00:00:00Z",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	sources := ProviderBumpSources{
		GeminiRegistryURL:     server.URL + "/gemini-registry",
		CodexRegistryURL:      server.URL + "/codex-registry",
		CodexReleaseAPIURLFmt: server.URL + "/codex-release/rust-v%s",
	}
	cutoff := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC).Add(-48 * time.Hour)
	held := func(version string) []ProviderBumpSkippedRelease {
		return []ProviderBumpSkippedRelease{{Version: version, PublishedAt: "2026-09-20T00:00:00Z", Reason: "current-newer-than-cooled-candidate"}}
	}

	gemini, err := selectNPMStable(sources.GeminiRegistryURL, "0.62.0", cutoff, parseStableVersion, server.Client())
	if err != nil {
		t.Fatalf("selectNPMStable() error = %v", err)
	}
	if gemini.TargetVersion != "0.62.0" || gemini.Changed || !reflect.DeepEqual(gemini.SkippedReleases, held("0.61.0")) {
		t.Fatalf("Gemini selection = %#v, want held at 0.62.0", gemini)
	}

	codex, err := selectCodexStable("0.158.0", cutoff, "", sources, server.Client())
	if err != nil {
		t.Fatalf("selectCodexStable() error = %v", err)
	}
	if codex.TargetVersion != "0.158.0" || codex.Changed || !reflect.DeepEqual(codex.SkippedReleases, held("0.157.0")) {
		t.Fatalf("Codex selection = %#v, want held at 0.158.0", codex)
	}

	// Negative control: an older current pin still moves forward to the
	// cooled-off release and records no hold.
	gemini, err = selectNPMStable(sources.GeminiRegistryURL, "0.60.0", cutoff, parseStableVersion, server.Client())
	if err != nil {
		t.Fatalf("selectNPMStable() error = %v", err)
	}
	if gemini.TargetVersion != "0.61.0" || !gemini.Changed || len(gemini.SkippedReleases) != 0 {
		t.Fatalf("Gemini selection = %#v, want bump to 0.61.0", gemini)
	}
}

// TestStableCandidatesFromRegistryStreamsLargePackuments proves a packument
// larger than the 16 MiB JSON cap still yields its dist-tags and time: the
// versions object comes first and is skipped, not held.
func TestStableCandidatesFromRegistryStreamsLargePackuments(t *testing.T) {
	filler := strings.Repeat("a", 20<<20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"name":"pkg","versions":{"1.2.3":{"readme":"`+filler+`","files":[[1,{"a":[]}]]}},"dist-tags":{"latest":"1.2.3"},"time":{"created":"2026-01-01T00:00:00Z","1.2.3":"2026-01-02T00:00:00Z"}}`)
	}))
	defer server.Close()
	candidates, _, err := stableCandidatesFromRegistry(server.URL, time.Time{}, "", parseStableVersion, server.Client())
	if err != nil {
		t.Fatalf("stableCandidatesFromRegistry() error = %v", err)
	}
	if len(candidates) != 1 || candidates[0].Raw != "1.2.3" {
		t.Fatalf("candidates = %v, want [1.2.3]", candidates)
	}
}

// TestDecodeNPMRegistryMetadataSkipsOutOfRangeNumbers proves a valid number
// that overflows float64 in a skipped value does not fail the decode.
func TestDecodeNPMRegistryMetadataSkipsOutOfRangeNumbers(t *testing.T) {
	var metadata npmRegistryMetadata
	body := `{"versions":{"1.2.3":{"size":1e1000000}},"dist-tags":{"latest":"1.2.3"},"time":{"1.2.3":"2026-01-02T00:00:00Z"}}`
	if err := decodeNPMRegistryMetadata(strings.NewReader(body), &metadata); err != nil {
		t.Fatalf("decodeNPMRegistryMetadata() error = %v", err)
	}
	if metadata.DistTags["latest"] != "1.2.3" || metadata.Time["1.2.3"] != "2026-01-02T00:00:00Z" {
		t.Fatalf("metadata = %#v, want latest 1.2.3 with its time", metadata)
	}
}

// The uncertified provider package.json pins follow the npm stable channel and
// the cool-off: a cooled release moves the pin, a fresh one does not, and the
// apply step rewrites only the planned dependency.
func TestUncertifiedProviderBumpsPlanAndApply(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/opencode-ai":
			writeRegistryMetadata(w, "1.3.0", map[string]string{
				"1.3.0": "2026-09-30T23:00:00Z",
				"1.2.0": "2026-09-20T00:00:00Z",
				"1.1.0": "2026-09-10T00:00:00Z",
			})
		case "/@demo%2fcli":
			writeRegistryMetadata(w, "2.0.0", map[string]string{"2.0.0": "2026-09-01T00:00:00Z"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	packageJSON := filepath.Join(dir, "package.json")
	if err := os.WriteFile(packageJSON, []byte("{\n  \"dependencies\": {\n    \"@demo/cli\": \"2.0.0\",\n    \"opencode-ai\": \"1.1.0\"\n  }\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC).Add(-48 * time.Hour)
	plan, err := planUncertifiedNPMBumps(packageJSON, cutoff, server.URL, server.Client())
	if err != nil {
		t.Fatalf("planUncertifiedNPMBumps() error = %v", err)
	}
	if got := plan["opencode-ai"]; got.TargetVersion != "1.2.0" || !got.Changed {
		t.Fatalf("opencode-ai selection = %#v, want a bump to the cooled 1.2.0", got)
	}
	if got := plan["@demo/cli"]; got.TargetVersion != "2.0.0" || got.Changed {
		t.Fatalf("@demo/cli selection = %#v, want it up to date", got)
	}
	planPath := filepath.Join(dir, "plan.json")
	content, err := json.Marshal(ProviderBumpPlan{Uncertified: plan})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplyUncertifiedProviderBumpPlan(planPath, packageJSON); err != nil {
		t.Fatalf("ApplyUncertifiedProviderBumpPlan() error = %v", err)
	}
	if got, _ := os.ReadFile(packageJSON); string(got) != "{\n  \"dependencies\": {\n    \"@demo/cli\": \"2.0.0\",\n    \"opencode-ai\": \"1.2.0\"\n  }\n}\n" {
		t.Fatalf("package.json after apply = %s", got)
	}
	// A range pin is not a reviewed exact pin.
	rangePath := filepath.Join(dir, "range-package.json")
	if err := os.WriteFile(rangePath, []byte(`{"dependencies":{"opencode-ai":"^1.1.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := planUncertifiedNPMBumps(rangePath, cutoff, server.URL, server.Client()); err == nil || !strings.Contains(err.Error(), `requires an exact stable or build-stamped opencode-ai pin, found "^1.1.0"`) {
		t.Fatalf("planUncertifiedNPMBumps(range pin) = %v", err)
	}
	// A plan that names a package the file does not pin fails closed.
	content, _ = json.Marshal(ProviderBumpPlan{Uncertified: map[string]ProviderBumpSelection{"evil-pkg": {TargetVersion: "1.0.0"}}})
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplyUncertifiedProviderBumpPlan(planPath, packageJSON); err == nil || !strings.Contains(err.Error(), "plans evil-pkg, which") {
		t.Fatalf("ApplyUncertifiedProviderBumpPlan(unpinned package) = %v", err)
	}
	// A symlinked package file is refused on the read, so the file that is
	// checked is the file that would be replaced, and the link target stays.
	content, _ = json.Marshal(ProviderBumpPlan{Uncertified: map[string]ProviderBumpSelection{"opencode-ai": {TargetVersion: "1.3.0"}}})
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "linked-package.json")
	if err := os.Symlink(packageJSON, linkPath); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(packageJSON)
	if err := ApplyUncertifiedProviderBumpPlan(planPath, linkPath); err == nil {
		t.Fatal("ApplyUncertifiedProviderBumpPlan(symlinked package) succeeded, want a no-follow refusal")
	}
	if after, _ := os.ReadFile(packageJSON); string(after) != string(before) {
		t.Fatalf("a symlinked package path changed its target: %s", after)
	}
}

// A build-stamped pin (0.0.<build>-g<commit>, the @ampcode/cli form) moves to
// the newest cooled build by build number. A release of another form, the
// placeholder tag, and a build after the cutoff stay out of the plan.
func TestUncertifiedProviderBumpsFollowBuildStampedPins(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/@demo%2fstamped" {
			http.NotFound(w, r)
			return
		}
		writeRegistryMetadata(w, "0.0.300-gccc333", map[string]string{
			"0.0.300-gccc333":   "2026-09-30T23:00:00Z",
			"0.0.200-gbbb222":   "2026-09-20T00:00:00Z",
			"0.0.90-gaaa111":    "2026-09-21T00:00:00Z",
			"0.0.0-placeholder": "2026-09-22T00:00:00Z",
			"9.9.9":             "2026-09-22T00:00:00Z",
		})
	}))
	defer server.Close()
	dir := t.TempDir()
	packageJSON := filepath.Join(dir, "package.json")
	if err := os.WriteFile(packageJSON, []byte(`{"dependencies":{"@demo/stamped":"0.0.90-gaaa111"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Date(2026, time.September, 29, 12, 0, 0, 0, time.UTC)
	plan, err := planUncertifiedNPMBumps(packageJSON, cutoff, server.URL, server.Client())
	if err != nil {
		t.Fatalf("planUncertifiedNPMBumps() error = %v", err)
	}
	if got := plan["@demo/stamped"]; got.TargetVersion != "0.0.200-gbbb222" || !got.Changed {
		t.Fatalf("@demo/stamped selection = %#v, want a bump to the cooled build 0.0.200-gbbb222", got)
	}
	// The build number orders the builds: a pin newer than the cooled build
	// stays.
	newerPath := filepath.Join(dir, "newer-package.json")
	if err := os.WriteFile(newerPath, []byte(`{"dependencies":{"@demo/stamped":"0.0.250-gddd444"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	newer, err := planUncertifiedNPMBumps(newerPath, cutoff, server.URL, server.Client())
	if got := newer["@demo/stamped"]; err != nil || got.TargetVersion != "0.0.250-gddd444" || got.Changed {
		t.Fatalf("@demo/stamped selection from a newer pin = %#v, %v, want the pin kept", got, err)
	}
	planPath := filepath.Join(dir, "plan.json")
	content, err := json.Marshal(ProviderBumpPlan{Uncertified: plan})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplyUncertifiedProviderBumpPlan(planPath, packageJSON); err != nil {
		t.Fatalf("ApplyUncertifiedProviderBumpPlan() error = %v", err)
	}
	if got, _ := os.ReadFile(packageJSON); string(got) != `{"dependencies":{"@demo/stamped":"0.0.200-gbbb222"}}`+"\n" {
		t.Fatalf("package.json after apply = %s", got)
	}
	// A prerelease that is not a build stamp is not an exact pin.
	content, _ = json.Marshal(ProviderBumpPlan{Uncertified: map[string]ProviderBumpSelection{"@demo/stamped": {TargetVersion: "0.0.0-placeholder"}}})
	if err := os.WriteFile(planPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplyUncertifiedProviderBumpPlan(planPath, packageJSON); err == nil || !strings.Contains(err.Error(), `non-exact @demo/stamped target version "0.0.0-placeholder"`) {
		t.Fatalf("ApplyUncertifiedProviderBumpPlan(placeholder) = %v", err)
	}
}
