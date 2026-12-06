// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package injection

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// linkedFile writes a file under dir and gives it a second hard link
// outside dir, as a host user would to slip a credential past the path
// denylist.
func linkedFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, filepath.Join(t.TempDir(), "second-name")); err != nil {
		t.Skipf("hard links unsupported here: %v", err)
	}
	return path
}

func requireHardLinkRefusal(t *testing.T, err error, wantPath string) {
	t.Helper()
	if !errors.Is(err, errMultiplyLinkedInjectionSource) {
		t.Fatalf("error = %v, want hard-link refusal", err)
	}
	if !strings.Contains(err.Error(), filepath.Base(wantPath)) {
		t.Fatalf("error = %v, want it to name %q", err, wantPath)
	}
}

func TestInjectionSourcesRejectHardLinkedFiles(t *testing.T) {
	t.Run("copy of a file", func(t *testing.T) {
		source := linkedFile(t, t.TempDir(), "token")
		_, err := copySource(Path(source), Path(filepath.Join(t.TempDir(), "out")))
		requireHardLinkRefusal(t, err, source)
	})
	t.Run("copy of a directory", func(t *testing.T) {
		dir := t.TempDir()
		child := linkedFile(t, dir, "token")
		_, err := copySource(Path(dir), Path(filepath.Join(t.TempDir(), "out")))
		requireHardLinkRefusal(t, err, child)
	})
	t.Run("document", func(t *testing.T) {
		source := linkedFile(t, t.TempDir(), "notes.md")
		err := stageFile(Path(source), Path(t.TempDir()), "documents/notes.md", newInjectionTreeBudget())
		requireHardLinkRefusal(t, err, source)
	})
	t.Run("direct mount of a file", func(t *testing.T) {
		source := linkedFile(t, t.TempDir(), "token")
		err := stageDirectMountEntry(source, filepath.Join(t.TempDir(), "staged"), newInjectionTreeBudget())
		requireHardLinkRefusal(t, err, source)
	})
	t.Run("direct mount of a directory", func(t *testing.T) {
		dir := t.TempDir()
		nested := filepath.Join(dir, "nested")
		if err := os.Mkdir(nested, 0o700); err != nil {
			t.Fatal(err)
		}
		child := linkedFile(t, nested, "token")
		err := stageDirectMountEntry(dir, filepath.Join(t.TempDir(), "staged"), newInjectionTreeBudget())
		requireHardLinkRefusal(t, err, child)
	})
}

func TestCopyDirContentsRejectsHardLinkedFile(t *testing.T) {
	dir := t.TempDir()
	child := linkedFile(t, dir, "token")
	source, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	err = copyDirContentsWithState(source, dir, t.TempDir(), newInjectionDestinationState(), newInjectionTreeBudget())
	requireHardLinkRefusal(t, err, child)
}

func TestInjectionSourcesAcceptSingleLinkFileAfterSecondLinkRemoved(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "token")
	if err := os.WriteFile(source, []byte("token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(t.TempDir(), "second-name")
	if err := os.Link(source, second); err != nil {
		t.Skipf("hard links unsupported here: %v", err)
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	if kind, err := copySource(Path(source), Path(filepath.Join(t.TempDir(), "out"))); err != nil || kind != "file" {
		t.Fatalf("copySource = %q, %v; want file, nil", kind, err)
	}
}
