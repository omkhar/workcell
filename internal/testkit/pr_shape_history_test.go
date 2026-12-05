package testkit

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// shapeHistoryFixture builds a repository whose feature head H changes 18
// files in three areas against main, which has a tip commit on top. P, the first 12 of those files, is a
// commit of its own, so a forged history that puts P under main makes the
// shape gate count only the last 6 files, in one area.
type shapeHistoryFixture struct {
	repo               string
	base, main, tip, p string
}

func newShapeHistoryFixture(t *testing.T) *shapeHistoryFixture {
	t.Helper()
	f := &shapeHistoryFixture{repo: t.TempDir()}
	origin := filepath.Join(t.TempDir(), "origin.git")
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", f.repo}, args...)...)
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v output=%q", args, err, string(output))
		}
		return strings.TrimSpace(string(output))
	}
	write := func(area string, count int) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(f.repo, area), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < count; i++ {
			name := filepath.Join(f.repo, area, "file"+string(rune('a'+i))+".txt")
			if err := os.WriteFile(name, []byte(area+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cmd := exec.Command("git", "init", "-q", "--bare", origin)
	cmd.Env = env
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v output=%q", err, string(output))
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Workcell Test")
	git("config", "user.email", "workcell-test@example.com")
	git("config", "commit.gpgsign", "false")
	git("remote", "add", "origin", origin)
	if err := os.WriteFile(filepath.Join(f.repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	f.base = git("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(f.repo, "base.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-q", "-am", "main")
	f.main = git("rev-parse", "HEAD")
	// main is not the tip: git reads a tip from its object, and only the
	// commits under it from the commit-graph.
	if err := os.WriteFile(filepath.Join(f.repo, "base.txt"), []byte("tip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("commit", "-q", "-am", "tip")
	f.tip = git("rev-parse", "HEAD")
	git("push", "-q", "-u", "origin", "main")
	git("switch", "-q", "-c", "feature", f.base)
	write("x", 6)
	write("y", 6)
	git("add", "-A")
	git("commit", "-q", "-m", "part one")
	f.p = git("rev-parse", "HEAD")
	write("z", 6)
	git("add", "-A")
	git("commit", "-q", "-m", "part two")
	return f
}

// shape runs check-pr-shape.sh with a limit of 10 files and 1 area, which
// the real head is over.
func (f *shapeHistoryFixture) shape(t *testing.T) (int, string) {
	t.Helper()
	scriptPath := filepath.Join(repoRoot(t), "scripts", "check-pr-shape.sh")
	return runBashProbe(t, `set -euo pipefail
`+ShellQuote(scriptPath)+` --repo-root `+ShellQuote(f.repo)+` --base-ref refs/remotes/origin/main --head-ref HEAD --max-files 10 --max-lines 1200 --max-areas 1 --max-binaries 0
`, nil)
}

func (f *shapeHistoryFixture) requireRefusal(t *testing.T) {
	t.Helper()
	code, output := f.shape(t)
	if code == 0 {
		t.Fatalf("check-pr-shape counted the forged history, not the head: %q", output)
	}
	if !strings.Contains(output, "changed_areas=3") {
		t.Fatalf("check-pr-shape did not count the three areas of the head: %q", output)
	}
	// The gate reads no graft file, and git says nothing about one.
	if strings.Contains(output, "graft") {
		t.Fatalf("check-pr-shape printed a graft hint: %q", output)
	}
}

// TestCheckPRShapeIgnoresGrafts: the session can write .git/info/grafts. A
// graft that makes P a parent of main moves the merge base to P.
func TestCheckPRShapeIgnoresGrafts(t *testing.T) {
	t.Parallel()
	f := newShapeHistoryFixture(t)
	if err := os.WriteFile(filepath.Join(f.repo, ".git", "info", "grafts"), []byte(f.main+" "+f.p+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.requireRefusal(t)
}

// TestCheckPRShapeIgnoresTheCommitGraph: the session can write the
// commit-graph, and git takes parents from it without reading the commits.
// The forged graph makes P the parent of main, as the graft above does.
func TestCheckPRShapeIgnoresTheCommitGraph(t *testing.T) {
	t.Parallel()
	f := newShapeHistoryFixture(t)
	// Generation version 1 keeps the generation numbers in CDAT, so the
	// forged entry can carry one that fits its new parent.
	cmd := exec.Command("git", "-C", f.repo, "-c", "commitGraph.generationVersion=1", "commit-graph", "write", "--reachable")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit-graph write: %v output=%q", err, string(output))
	}
	graphPath := filepath.Join(f.repo, ".git", "objects", "info", "commit-graph")
	graph, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	setCommitGraphParent(t, graph, f.main, f.p)
	setCommitGraphParent(t, graph, f.tip, f.main)
	// Git writes the commit-graph read-only.
	if err := os.Chmod(graphPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(graphPath, graph, 0o644); err != nil {
		t.Fatal(err)
	}
	// The forged graph works: git with the graph sees P under main.
	check := exec.Command("git", "-C", f.repo, "merge-base", "origin/main", "HEAD")
	check.Env = cmd.Env
	if out, err := check.Output(); err != nil || strings.TrimSpace(string(out)) != f.p {
		t.Fatalf("the forged commit-graph did not move the merge base to P: %q %v", out, err)
	}
	f.requireRefusal(t)
}

// setCommitGraphParent rewrites the first parent of commit to parent, and its
// generation to fit, in a SHA-1 commit-graph file of generation version 1.
func setCommitGraphParent(t *testing.T, graph []byte, commit, parent string) {
	t.Helper()
	const hashLen = 20
	if len(graph) < 8 || string(graph[:4]) != "CGPH" {
		t.Fatal("not a commit-graph file")
	}
	chunks := int(graph[6])
	offsets := map[string]uint64{}
	for i := 0; i < chunks; i++ {
		entry := graph[8+12*i:]
		offsets[string(entry[:4])] = binary.BigEndian.Uint64(entry[4:12])
	}
	oidl, okL := offsets["OIDL"]
	cdat, okD := offsets["CDAT"]
	if !okL || !okD {
		t.Fatal("commit-graph has no OIDL or CDAT chunk")
	}
	count := int(binary.BigEndian.Uint32(graph[offsets["OIDF"]+255*4:]))
	position := func(oid string) int {
		raw, err := hex.DecodeString(oid)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < count; i++ {
			if bytes.Equal(graph[oidl+uint64(i*hashLen):oidl+uint64((i+1)*hashLen)], raw) {
				return i
			}
		}
		t.Fatalf("commit %s is not in the commit-graph", oid)
		return -1
	}
	entry := cdat + uint64(position(commit)*(hashLen+16))
	parentEntry := cdat + uint64(position(parent)*(hashLen+16))
	binary.BigEndian.PutUint32(graph[entry+hashLen:], uint32(position(parent)))
	// A generation number is the top 30 bits of the word after the parents.
	// Git stops a walk at a parent whose generation is not below the child's.
	parentGeneration := binary.BigEndian.Uint32(graph[parentEntry+hashLen+8:]) >> 2
	word := binary.BigEndian.Uint32(graph[entry+hashLen+8:])
	binary.BigEndian.PutUint32(graph[entry+hashLen+8:], (parentGeneration+1)<<2|word&3)
}
