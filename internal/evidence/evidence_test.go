package evidence

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSection(t *testing.T) {
	text := "I looked.\nEVIDENCE: early mention\nmore\nSTATUS: DONE\n**EVIDENCE:** a.go:3 and\n`b.go:1-2`\nASSUMPTIONS: none\nBLOCKERS: none"
	sec, ok := Section(text)
	if !ok || sec != "a.go:3 and\n`b.go:1-2`" {
		t.Fatalf("%v %q", ok, sec)
	}
	if _, ok := Section("STATUS: DONE\nno report"); ok {
		t.Fatal("no EVIDENCE line")
	}
}

func TestCitations(t *testing.T) {
	text := "internal/runner/runner.go:679, a.go:3-5, docs/x.md#L10-L12, a.go:3-5 again, " +
		"https://example.com/x.go:12, STATUS:1, v1:2, C:\\repo\\main.go:4, `cmd/openroute/main.go:7:3`"
	got := Citations(text)
	want := []struct {
		path       string
		start, end int
	}{
		{"internal/runner/runner.go", 679, 679},
		{"a.go", 3, 5},
		{"docs/x.md", 10, 12},
		{`C:\repo\main.go`, 4, 4},
		{"cmd/openroute/main.go", 7, 7},
	}
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for i, w := range want {
		if got[i].Path != w.path || got[i].Start != w.start || got[i].End != w.end {
			t.Fatalf("%d: %+v, want %+v", i, got[i], w)
		}
	}
}

func TestCheck(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "pkg"), 0o755)
	os.WriteFile(filepath.Join(root, "pkg", "a.go"), []byte("1\n2\n3\n"), 0o644)
	abs := filepath.Join(root, "pkg", "a.go")
	cites := Check(Citations("pkg/a.go:3 pkg/a.go:2-9 pkg/missing.go:1 ../outside.go:1 "+abs+":1 pkg\\a.go:1"), root)
	if len(cites) != 6 {
		t.Fatalf("%+v", cites)
	}
	if !cites[0].OK || cites[1].OK || !strings.Contains(cites[1].Problem, "past the end (3 lines)") {
		t.Fatalf("%+v", cites[:2])
	}
	if cites[2].Problem != "no such file" || cites[3].Problem != "outside the project" {
		t.Fatalf("%+v", cites[2:4])
	}
	if !cites[4].OK || cites[4].Path != "pkg/a.go" || !cites[5].OK {
		t.Fatalf("%+v", cites[4:])
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	git(t, root, "init", "-q")
	os.WriteFile(filepath.Join(root, "kept.txt"), []byte("a\nb\n"), 0o644)
	os.WriteFile(filepath.Join(root, "old.txt"), []byte("x\n"), 0o644)
	git(t, root, "add", ".")
	git(t, root, "commit", "-q", "-m", "init")
	os.WriteFile(filepath.Join(root, "old.txt"), []byte("y\n"), 0o644) // changed before the run
	before, ok := Snapshot(root)
	if !ok || !before["old.txt"] {
		t.Fatal(before)
	}
	os.WriteFile(filepath.Join(root, "kept.txt"), []byte("a\nB\nc\n"), 0o644)
	os.WriteFile(filepath.Join(root, "new.txt"), []byte("1\n2\n"), 0o644)
	rep := Gather("STATUS: DONE\nEVIDENCE: kept.txt:3", root, before, true)
	if !rep.GitOK || len(rep.Changes) != 3 || len(rep.Bad()) != 0 {
		t.Fatalf("%+v", rep)
	}
	byPath := map[string]Change{}
	for _, c := range rep.Changes {
		byPath[c.Path] = c
	}
	k, n, o := byPath["kept.txt"], byPath["new.txt"], byPath["old.txt"]
	if k.Added == nil || *k.Added != 2 || *k.Removed != 1 || k.Preexisting {
		t.Fatalf("%+v", k)
	}
	if n.Status != "??" || n.Added == nil || *n.Added != 2 || !o.Preexisting {
		t.Fatalf("%+v %+v", n, o)
	}
	if s := rep.Summary(); s != "evidence: 1 citation, all found; 2 files changed (+4 -1)" {
		t.Fatal(s)
	}
	j := rep.JSON()
	if j.Val("lines_added") != 4 || j.Val("bad_citations") != 0 {
		t.Fatal(j)
	}
}

func TestSummaryWithoutEvidence(t *testing.T) {
	rep := Gather("STATUS: DONE", t.TempDir(), nil, false)
	if rep.Summary() != "evidence: no EVIDENCE line in the report" {
		t.Fatal(rep.Summary())
	}
	rep = Gather("STATUS: DONE\nEVIDENCE: nope.go:1", t.TempDir(), nil, false)
	if rep.Summary() != "evidence: 1 citation, 1 not found" {
		t.Fatal(rep.Summary())
	}
}
