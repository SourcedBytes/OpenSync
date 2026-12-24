package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func filesTestGit(t *testing.T, root string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func filesTestCommit(t *testing.T, root string) {
	t.Helper()
	filesTestGit(t, root, "add", "--all")
	filesTestGit(t, root, "-c", "user.email=t@e", "-c", "user.name=t", "commit", "-qm", "initial")
}

func filesTestWrite(t *testing.T, root, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, path), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestFilesServiceTree(t *testing.T) {
	root := t.TempDir()
	filesTestGit(t, root, "init", "-q")
	for _, dir := range []string{"a-dir", "Z-dir", "ignored-dir"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	filesTestWrite(t, root, ".gitignore", []byte("*.tmp\nignored-dir/\n"))
	for _, name := range []string{"b.txt", "Y.txt", "ignored.tmp", "Z-dir/file.txt", "Z-dir/ignored.tmp"} {
		filesTestWrite(t, root, name, []byte("content"))
	}
	s := &FilesService{}
	entries, err := s.Tree(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	if want := []string{"a-dir", "Z-dir", ".gitignore", "b.txt", "Y.txt"}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %q, want %q", paths, want)
	}
	entries, err = s.Tree(root, "Z-dir")
	want := []FileEntry{{Name: "file.txt", Path: "Z-dir/file.txt", Size: 7}}
	if err != nil || !reflect.DeepEqual(entries, want) {
		t.Fatalf("nested entries = %+v, %v; want %+v", entries, err, want)
	}
}

func TestFilesServiceRead(t *testing.T) {
	root := t.TempDir()
	s := &FilesService{}
	for _, tt := range []struct {
		name             string
		data             []byte
		text             string
		binary, tooLarge bool
	}{
		{name: "normal", data: []byte("hello\n"), text: "hello\n"},
		{name: "zero-byte", data: []byte{'a', 0}, binary: true},
		{name: "invalid-utf8", data: []byte{0xff}, binary: true},
		{name: "too-large", data: bytes.Repeat([]byte{'x'}, fileReadLimit+1), tooLarge: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filesTestWrite(t, root, tt.name, tt.data)
			got, err := s.Read(root, tt.name)
			want := FileContent{tt.name, tt.text, tt.binary, tt.tooLarge, int64(len(tt.data))}
			if err != nil || got != want {
				t.Fatalf("Read: path=%q text length=%d binary=%t tooLarge=%t size=%d err=%v", got.Path, len(got.Text), got.Binary, got.TooLarge, got.Size, err)
			}
		})
	}
	if _, err := s.Read(root, "."); err == nil {
		t.Fatal("Read accepted a directory")
	}
}

func TestResolveInRoot(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	filesTestWrite(t, outside, "secret", []byte("secret"))
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../x", filepath.Join(outside, "secret"), "link/secret", "link/missing"} {
		if got, err := resolveInRoot(root, path); !errors.Is(err, errOutsideProject) {
			t.Errorf("resolveInRoot(%q) = %q, %v; want outside-project error", path, got, err)
		}
	}
}

func TestFilesServiceChanges(t *testing.T) {
	root := t.TempDir()
	s := &FilesService{}
	got, err := s.Changes(root)
	if err != nil || got.Repo || got.Message != "This folder is not a git repository." || len(got.Changes) != 0 {
		t.Fatalf("non-repo Changes = %+v, %v", got, err)
	}
	filesTestGit(t, root, "init", "-q")
	filesTestWrite(t, root, "modified.txt", []byte("old\n"))
	filesTestWrite(t, root, "old name.txt", []byte("rename me\n"))
	filesTestCommit(t, root)
	filesTestWrite(t, root, "modified.txt", []byte("new\n"))
	filesTestWrite(t, root, "untracked.txt", []byte("untracked\n"))
	filesTestGit(t, root, "mv", "old name.txt", "new name.txt")
	got, err = s.Changes(root)
	want := []Change{{"modified.txt", "M", false}, {"new name.txt", "R", true}, {"untracked.txt", "?", false}}
	if err != nil || !got.Repo || got.Message != "" || !reflect.DeepEqual(got.Changes, want) {
		t.Fatalf("Changes = %+v, %v; want %+v", got, err, want)
	}
}

func TestFilesServiceDiff(t *testing.T) {
	root := t.TempDir()
	s := &FilesService{}
	filesTestGit(t, root, "init", "-q")
	filesTestWrite(t, root, "tracked.txt", []byte("first\nold\nlast\n"))
	filesTestCommit(t, root)
	filesTestWrite(t, root, "tracked.txt", []byte("first\nnew\nextra\nlast\n"))
	got, err := s.Diff(root, "tracked.txt")
	want := FileDiff{Path: "tracked.txt", Lines: []DiffLine{
		{Kind: "hunk", Text: "@@ -1,3 +1,4 @@"},
		{"context", "first", 1, 1}, {"del", "old", 2, 0},
		{"add", "new", 0, 2}, {"add", "extra", 0, 3}, {"context", "last", 3, 4},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("tracked Diff = %+v, %v; want %+v", got, err, want)
	}
	filesTestWrite(t, root, "untracked.txt", []byte("one\n\nthree"))
	got, err = s.Diff(root, "untracked.txt")
	want = FileDiff{Path: "untracked.txt", Lines: []DiffLine{{"add", "one", 0, 1}, {"add", "", 0, 2}, {"add", "three", 0, 3}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("untracked Diff = %+v, %v; want %+v", got, err, want)
	}
}

func TestFilesServiceDiffUnbornHead(t *testing.T) {
	root := t.TempDir()
	filesTestGit(t, root, "init", "-q")
	filesTestWrite(t, root, "new.txt", []byte("staged\n"))
	filesTestGit(t, root, "add", "new.txt")
	filesTestWrite(t, root, "new.txt", []byte("worktree\n"))
	got, err := (&FilesService{}).Diff(root, "new.txt")
	want := []DiffLine{
		{Kind: "hunk", Text: "@@ -0,0 +1 @@"}, {"add", "staged", 0, 1},
		{Kind: "hunk", Text: "@@ -1 +1 @@"}, {"del", "staged", 1, 0}, {"add", "worktree", 0, 1},
	}
	if err != nil || !reflect.DeepEqual(got.Lines, want) {
		t.Fatalf("Diff = %+v, %v; want %+v", got, err, want)
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	patch := "diff --git a/a b/a\nindex abc..def 100644\n--- a/a\n+++ b/a\n" +
		"@@ -2,2 +2,2 @@\n keep\n-old\n+new\n" +
		"@@ -10 +12,2 @@ section\n---old\n+++new\n+extra\n\\ No newline at end of file\n" +
		"diff --git a/b b/b\nBinary files a/b and b/b differ\n"
	got, binary := parseUnifiedDiff(patch)
	want := []DiffLine{
		{Kind: "hunk", Text: "@@ -2,2 +2,2 @@"}, {"context", "keep", 2, 2}, {"del", "old", 3, 0}, {"add", "new", 0, 3},
		{Kind: "hunk", Text: "@@ -10 +12,2 @@ section"}, {"del", "--old", 10, 0}, {"add", "++new", 0, 12}, {"add", "extra", 0, 13},
	}
	if !binary || !reflect.DeepEqual(got, want) {
		t.Fatalf("parseUnifiedDiff = %+v, %t; want %+v, true", got, binary, want)
	}
}

func TestFilesServiceSearch(t *testing.T) {
	root := t.TempDir()
	filesTestGit(t, root, "init", "-q")
	if err := os.MkdirAll(filepath.Join(root, "internal", "ledger"), 0700); err != nil {
		t.Fatal(err)
	}
	filesTestWrite(t, root, ".gitignore", []byte("*.tmp\n"))
	for _, name := range []string{"internal/ledger/ledger.go", "internal/ledger/ledger_test.go", "README.md", "old.tmp", "docs-ledger.md"} {
		filesTestWrite(t, root, name, []byte("x"))
	}
	filesTestCommit(t, root)
	filesTestWrite(t, root, "internal/ledger/new.go", []byte("x")) // untracked files are listed too
	s := &FilesService{}

	got, err := s.Search(root, "ledger", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"internal/ledger/ledger.go", "internal/ledger/ledger_test.go", "docs-ledger.md", "internal/ledger/new.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Search(ledger) = %v, want %v", got, want)
	}
	if got, _ := s.Search(root, "ledger test", 0); !reflect.DeepEqual(got, []string{"internal/ledger/ledger_test.go"}) {
		t.Fatalf("Search(ledger test) = %v", got)
	}
	if got, _ := s.Search(root, "tmp", 0); len(got) != 0 {
		t.Fatalf("ignored file listed: %v", got)
	}
	if got, _ := s.Search(root, "", 2); len(got) != 2 {
		t.Fatalf("limit not applied: %v", got)
	}
}

func TestFilesServiceSearchWithoutGit(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"src", ".cache", "node_modules/pkg"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"src/app.ts", ".cache/app.ts", "node_modules/pkg/app.ts"} {
		filesTestWrite(t, root, name, []byte("x"))
	}
	got, err := (&FilesService{}).Search(root, "app", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"src/app.ts"}) {
		t.Fatalf("Search = %v", got)
	}
}
