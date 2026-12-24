package graph

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A node-link graph: api/server.go uses auth/login.go, which uses db/store.go;
// cli/main.go uses api/server.go.
const sample = `{"directed": true, "multigraph": false, "graph": {},
 "nodes": [
  {"id": "login", "label": "Login()", "source_file": "auth/login.go", "community": 1},
  {"id": "hash", "label": "hashPassword", "source_file": "auth/hash.go:12", "community": 1},
  {"id": "store", "label": "Store", "source_file": "db/store.go", "community": 2},
  {"id": "server", "label": "Server", "source_file": "api/server.go", "community": 3},
  {"id": "main", "label": "main", "source_file": "cli/main.go", "community": 3},
  {"id": "far", "label": "Far", "source_file": "x/far.go", "community": 4}
 ],
 "links": [
  {"source": "login", "target": "hash", "relation": "calls"},
  {"source": "login", "target": "store", "relation": "calls"},
  {"source": "server", "target": "login", "relation": "calls"},
  {"source": "main", "target": "server", "relation": "calls"},
  {"source": "far", "target": "main", "relation": "calls"}
 ]}`

func writeGraph(t *testing.T, root, text string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(GraphFile))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMeasure(t *testing.T) {
	g, err := Load(writeGraph(t, t.TempDir(), sample))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(g.SortedFiles(), ",") != "api/server.go,auth/hash.go,auth/login.go,cli/main.go,db/store.go,x/far.go" {
		t.Fatal(g.SortedFiles())
	}
	s := g.Measure("Task: fix Login in auth/login.go", []string{"auth/login.go"})
	// Two hops from login: hash, store, server (1), main (2).
	if s.Seeds != 1 || s.Files != 5 || s.Packages != 4 || s.Relationships != 4 || s.Communities != 3 {
		t.Fatalf("%+v", s)
	}
	// Dependents of login: server, then main, then far.
	if s.MaxDepth != 3 {
		t.Fatalf("%+v", s)
	}
	if s := g.Measure("Task: tune hashPassword", nil); s.Seeds != 1 || s.MaxDepth != 4 {
		t.Fatalf("%+v", s)
	}
	if s := g.Measure("Task: nothing related", nil); s.Seeds != 0 || s.Files != 0 {
		t.Fatalf("%+v", s)
	}
	// "edges" instead of "links" also loads.
	g, _ = Load(writeGraph(t, t.TempDir(), strings.Replace(sample, `"links"`, `"edges"`, 1)))
	if len(g.edges) != 5 {
		t.Fatal(len(g.edges))
	}
	if _, err := Load(writeGraph(t, t.TempDir(), "{")); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestProvenance(t *testing.T) {
	root := t.TempDir()
	git(t, root, "init", "-q")
	os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644)
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "x")
	p := writeGraph(t, root, sample)
	future := time.Now().Add(time.Hour)
	os.Chtimes(p, future, future)

	s, ok, err := ForBrief(root, "Task: fix Login", nil)
	if !ok || err != nil || !s.Fresh || s.Commit == "" || s.Built == "" || s.Seeds != 1 {
		t.Fatalf("%v %v %+v", ok, err, s)
	}
	if line := ProvenanceLine(s); !strings.Contains(line, "fresh") || !strings.Contains(line, s.Commit) {
		t.Fatal(line)
	}

	// A file edited after the graph makes it stale.
	later := future.Add(time.Hour)
	os.WriteFile(filepath.Join(root, "a.go"), []byte("package a // changed\n"), 0o644)
	os.Chtimes(filepath.Join(root, "a.go"), later, later)
	s, _, _ = ForBrief(root, "Task: fix Login", nil)
	if s.Fresh || s.Changed != 1 || !strings.Contains(s.Stale, "1 files changed") {
		t.Fatalf("%+v", s)
	}

	// A commit newer than the graph makes it stale.
	past := time.Now().Add(-48 * time.Hour)
	os.Chtimes(p, past, past)
	s, _, _ = ForBrief(root, "Task: fix Login", nil)
	if s.Fresh || !strings.Contains(s.Stale, "last commit is newer") {
		t.Fatalf("%+v", s)
	}

	if _, ok, _ := ForBrief(t.TempDir(), "x", nil); ok {
		t.Fatal("no graph should give ok=false")
	}
}
