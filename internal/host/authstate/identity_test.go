// SPDX-License-Identifier: Apache-2.0
// Copyright 2026 Omkhar Arasaratnam

package authstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeIdentityFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A second path to a denied root, such as a hard link, a bind mount or a
// macOS firmlink, does not share the root's path. The symlinks here stand in
// for the bind mount and the firmlink, which a test cannot create.
func TestForbiddenCredentialSourceRootRejectsSecondPathToRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	netrc := filepath.Join(home, ".netrc")
	writeIdentityFixture(t, netrc)
	writeIdentityFixture(t, filepath.Join(home, ".ssh", "id_ed25519"))

	hardLink := filepath.Join(home, "elsewhere", "netrc")
	if err := os.MkdirAll(filepath.Dir(hardLink), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(netrc, hardLink); err != nil {
		t.Skipf("hard links unsupported here: %v", err)
	}
	sshAlias := filepath.Join(home, "ssh-alias")
	if err := os.Symlink(filepath.Join(home, ".ssh"), sshAlias); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, source, want string
	}{
		{"hard link to a file root", hardLink, netrc},
		{"file under a second path to a directory root", filepath.Join(sshAlias, "id_ed25519"), filepath.Join(home, ".ssh")},
		{"second path to a directory root", sshAlias, filepath.Join(home, ".ssh")},
		{"missing file under a second path to a directory root", filepath.Join(sshAlias, "absent"), filepath.Join(home, ".ssh")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, check := range map[string]func(string) (string, bool, error){
				"file":      ForbiddenCredentialSourceRoot,
				"directory": ForbiddenCredentialDirectorySourceRoot,
			} {
				root, ok, err := check(tc.source)
				if err != nil {
					t.Fatalf("%s check: %v", name, err)
				}
				if !ok || root != tc.want {
					t.Fatalf("%s check(%q) = %q, %v; want %q, true", name, tc.source, root, ok, tc.want)
				}
			}
			if err := RejectCredentialSource(tc.source, "credential"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RejectCredentialSource(%q) = %v, want a refusal naming %q", tc.source, err, tc.want)
			}
		})
	}
}

func TestForbiddenCredentialDirectorySourceRootRejectsSecondPathToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeIdentityFixture(t, filepath.Join(home, ".aws", "credentials"))
	homeAlias := filepath.Join(t.TempDir(), "home-alias")
	if err := os.Symlink(home, homeAlias); err != nil {
		t.Fatal(err)
	}

	root, ok, err := ForbiddenCredentialDirectorySourceRoot(homeAlias)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".aws"); !ok || root != want {
		t.Fatalf("directory check(%q) = %q, %v; want %q, true", homeAlias, root, ok, want)
	}
	// A file source at the same place holds nothing, so only the directory
	// check refuses it.
	if root, ok, err := ForbiddenCredentialSourceRoot(homeAlias); err != nil || ok {
		t.Fatalf("file check(%q) = %q, %v, %v; want no refusal", homeAlias, root, ok, err)
	}
}

func TestForbiddenCredentialSourceRootByIdentityAllowsUnrelatedPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeIdentityFixture(t, filepath.Join(home, ".ssh", "id_ed25519"))
	writeIdentityFixture(t, filepath.Join(home, ".netrc"))
	unrelated := filepath.Join(home, "notes", "todo.md")
	writeIdentityFixture(t, unrelated)
	// ~/.config is a file here, so ~/.config/gh cannot exist. That is a
	// missing root, not a reason to refuse.
	writeIdentityFixture(t, filepath.Join(home, ".config"))

	for _, source := range []string{
		unrelated,
		filepath.Join(home, "notes"),
		filepath.Join(home, "absent", "deeper"),
		filepath.Join(home, ".config", "gh-export"),
	} {
		for name, check := range map[string]func(string) (string, bool, error){
			"file":      ForbiddenCredentialSourceRoot,
			"directory": ForbiddenCredentialDirectorySourceRoot,
		} {
			if root, ok, err := check(source); err != nil || ok {
				t.Fatalf("%s check(%q) = %q, %v, %v; want no refusal", name, source, root, ok, err)
			}
		}
	}
}

func TestForbiddenCredentialSourceRootByIdentityFailsClosedOnStatError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	locked := filepath.Join(home, ".config")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	source := filepath.Join(home, "notes.md")
	writeIdentityFixture(t, source)
	if _, _, err := ForbiddenCredentialSourceRoot(source); err == nil || !strings.Contains(err.Error(), "stat ") {
		t.Fatalf("ForbiddenCredentialSourceRoot error = %v, want a stat failure", err)
	}
}
