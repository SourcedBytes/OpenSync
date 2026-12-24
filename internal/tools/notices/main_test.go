package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeFixture(t *testing.T, root, name, text string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestCollectModuleWalk(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "module")
	writeFixture(t, parent, "LICENSE", "outside the module")
	writeFixture(t, root, "lIcEnCe.md", "module text")
	writeFixture(t, root, "internal/vendor/widget/NOTICE.txt", "vendored text")
	writeFixture(t, root, "internal/vendor/widget/NOTICE.GO", "Go source")
	writeFixture(t, root, "internal/vendor/widget/COPYING-dir/ignored", "inside a directory")
	writeFixture(t, root, "internal/vendor/widget/pkg/source.go", "package pkg")
	writeFixture(t, root, "unrelated/LICENSE", "uncompiled text")

	module := goModule{Path: "example.com/module", Dir: root}
	dirs := map[string]struct{}{
		filepath.Join(root, "internal", "vendor", "widget", "pkg"): {},
		filepath.Join(root, "internal", "vendor", "widget"):        {},
	}
	got := make(licences)
	if err := collectModule(got, module, dirs); err != nil {
		t.Fatal(err)
	}
	want := licences{
		"example.com/module":                        {"module text": {}},
		"example.com/module/internal/vendor/widget": {"vendored text": {}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("licences = %v, want %v", got, want)
	}
}

func TestCollectModuleMissingLicence(t *testing.T) {
	root := t.TempDir()
	module := goModule{Path: "example.com/missing", Dir: root}
	err := collectModule(make(licences), module, map[string]struct{}{root: {}})
	if err == nil || !strings.Contains(err.Error(), "no licence file found for Go module "+module.Path) {
		t.Fatalf("expected missing licence error naming %s, got %v", module.Path, err)
	}
}

func TestRender(t *testing.T) {
	all := make(licences)
	all.add("z", "Different")
	all.add("b", "\r\n\t\r\n  Shared  \r\nSecond\t\r\n \r\n")
	all.add("a", "  Shared\nSecond")
	all.add("a", "  Shared\nSecond\n")
	all.add("a", "  Another")
	got, count := render(all)
	sep := strings.Repeat("=", 80) + "\n"
	want := header + "\n" + sep + "a\n\n  Another\n\n" +
		sep + "a\nb\n\n  Shared\nSecond\n\n" + sep + "z\n\nDifferent\n"
	if count != 3 || string(got) != want {
		t.Fatalf("render = %q (%d groups), want %q (3 groups)", got, count, want)
	}
}

func TestCollectNPMFilter(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "package-lock.json", `{
  "lockfileVersion": 3,
  "packages": {
    "": {},
    "node_modules/parent": {"dev": true},
    "node_modules/parent/node_modules/@scope/prod": {"dev": false},
    "node_modules/dev-optional": {"devOptional": true},
    "node_modules/optional": {"optional": true},
    "node_modules/@wailsio/runtime": {}
  }
}`)
	writeFixture(t, root, "node_modules/parent/node_modules/@scope/prod/CoPyInG", "npm text")
	writeFixture(t, root, "node_modules/@wailsio/runtime/package.json", "{}")
	got, err := collectNPM(root, map[string]struct{}{"Wails text": {}})
	if err != nil {
		t.Fatal(err)
	}
	want := licences{"@scope/prod": {"npm text": {}}, "@wailsio/runtime": {"Wails text": {}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("licences = %v, want %v", got, want)
	}
}
