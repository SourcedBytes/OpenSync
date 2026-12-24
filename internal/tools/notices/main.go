package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

const (
	outputFile  = "THIRD_PARTY_NOTICES.txt"
	updateCmd   = "go run ./internal/tools/notices"
	wailsModule = "github.com/wailsapp/wails/v3"
	header      = "openroute includes the open-source software listed below.\n" +
		"Each licence applies to the components named above it.\n"
)

type licences map[string]map[string]struct{}

func (l licences) add(component, text string) {
	if l[component] == nil {
		l[component] = make(map[string]struct{})
	}
	l[component][normalize(text)] = struct{}{}
}

func main() {
	check := flag.Bool("check", false, "check that the notices are up to date without writing")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(check bool) error {
	stale := fmt.Errorf("%s is missing or out of date; run %s", outputFile, updateCmd)
	var current []byte
	if check {
		var err error
		current, err = os.ReadFile(outputFile)
		if errors.Is(err, os.ErrNotExist) {
			return stale
		}
		if err != nil {
			return err
		}
	}
	goLicences, err := collectGo()
	if err != nil {
		return err
	}
	npmLicences, err := collectNPM(filepath.Join("desktop", "frontend"), goLicences[wailsModule])
	if err != nil {
		return err
	}
	goCount := len(goLicences)
	for name, texts := range npmLicences {
		for text := range texts {
			goLicences.add(name, text)
		}
	}
	data, groups := render(goLicences)
	if check {
		if !bytes.Equal(data, current) {
			return stale
		}
		return nil
	}
	if err := os.WriteFile(outputFile, data, 0644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s: %d bytes, %d Go components, %d npm components, %d groups\n",
		outputFile, len(data), goCount, len(npmLicences), groups)
	return nil
}

type goModule struct {
	Path, Dir string
	Main      bool
}

func collectGo() (licences, error) {
	builds := []struct{ dir, pkg, os, cgo, tags string }{
		{".", "./cmd/openroute", "darwin", "0", ""},
		{".", "./cmd/openroute", "linux", "0", ""},
		{".", "./cmd/openroute", "windows", "0", ""},
		{"desktop", ".", "darwin", "1", "production,private_mac_apis"},
		{"desktop", ".", "windows", "0", "production"},
		{"desktop", ".", "linux", "1", "production,gtk3"},
	}
	modules := make(map[goModule]map[string]struct{})
	for _, build := range builds {
		for _, arch := range []string{"amd64", "arm64"} {
			args := []string{"list", "-deps", "-json=ImportPath,Dir,Standard,Module"}
			if build.tags != "" {
				args = append(args, "-tags="+build.tags)
			}
			cmd := exec.Command("go", append(args, build.pkg)...)
			cmd.Dir = build.dir
			cmd.Env = append(cmd.Environ(), "GOOS="+build.os, "GOARCH="+arch, "CGO_ENABLED="+build.cgo)
			data, err := goOutput(cmd)
			if err != nil {
				return nil, fmt.Errorf("go list in %s for %s/%s: %w", build.dir, build.os, arch, err)
			}
			decoder := json.NewDecoder(bytes.NewReader(data))
			for {
				var pkg struct {
					ImportPath, Dir string
					Standard        bool
					Module          *goModule
				}
				if err := decoder.Decode(&pkg); err != nil {
					if err == io.EOF {
						break
					}
					return nil, fmt.Errorf("decode go list output: %w", err)
				}
				if pkg.Standard || (pkg.Module != nil && (pkg.Module.Main || strings.HasPrefix(pkg.Module.Path, "openrouting"))) {
					continue
				}
				if pkg.Module == nil || pkg.Module.Dir == "" || pkg.Dir == "" {
					return nil, fmt.Errorf("missing Go package or module directory for %s", pkg.ImportPath)
				}
				if modules[*pkg.Module] == nil {
					modules[*pkg.Module] = make(map[string]struct{})
				}
				modules[*pkg.Module][pkg.Dir] = struct{}{}
			}
		}
	}
	result := make(licences)
	for module, dirs := range modules {
		if err := collectModule(result, module, dirs); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Dir = "."
	data, err := goOutput(cmd)
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}
	root := strings.TrimSpace(string(data))
	text, err := os.ReadFile(filepath.Join(root, "LICENSE"))
	if errors.Is(err, os.ErrNotExist) {
		text, err = os.ReadFile(filepath.Join(filepath.Dir(root), "LICENSE"))
	}
	if err != nil {
		return nil, fmt.Errorf("Go standard library and runtime licence (GOROOT or its parent): %w", err)
	}
	result.add("Go standard library and runtime", string(text))
	return result, nil
}

func goOutput(cmd *exec.Cmd) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil && stderr.Len() > 0 {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return data, err
}

func collectModule(result licences, module goModule, dirs map[string]struct{}) error {
	root := filepath.Clean(module.Dir)
	seen := make(map[string]bool)
	found := false
	for dir := range dirs {
		for dir = filepath.Clean(dir); !seen[dir]; dir = filepath.Dir(dir) {
			rel, err := filepath.Rel(root, dir)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return fmt.Errorf("package directory %s is outside module %s (%s)", dir, module.Path, root)
			}
			name := module.Path
			if rel != "." {
				name += "/" + filepath.ToSlash(rel)
			}
			texts, err := readLicences(dir)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			for _, text := range texts {
				result.add(name, text)
				found = true
			}
			seen[dir] = true
			if rel == "." {
				break
			}
		}
	}
	if !found {
		return fmt.Errorf("no licence file found for Go module %s", module.Path)
	}
	return nil
}

func readLicences(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, entry := range entries {
		name := strings.ToUpper(entry.Name())
		if entry.IsDir() || strings.HasSuffix(name, ".GO") {
			continue
		}
		if !strings.HasPrefix(name, "LICENSE") && !strings.HasPrefix(name, "LICENCE") &&
			!strings.HasPrefix(name, "COPYING") && !strings.HasPrefix(name, "NOTICE") {
			continue
		}
		text, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		texts = append(texts, string(text))
	}
	return texts, nil
}

func collectNPM(frontend string, wailsTexts map[string]struct{}) (licences, error) {
	if info, err := os.Stat(filepath.Join(frontend, "node_modules")); errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil, fmt.Errorf("node_modules missing in %s; run npm ci there", frontend)
	} else if err != nil {
		return nil, err
	}
	lockPath := filepath.Join(frontend, "package-lock.json")
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return nil, err
	}
	var lock struct {
		LockfileVersion int
		Packages        map[string]struct{ Dev, DevOptional, Optional bool }
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("decode %s: %w", lockPath, err)
	}
	if lock.LockfileVersion != 3 || lock.Packages == nil {
		return nil, fmt.Errorf("%s must be a version 3 lockfile with a packages object", lockPath)
	}
	result := make(licences)
	for key, pkg := range lock.Packages {
		if key == "" || pkg.Dev || pkg.DevOptional || pkg.Optional {
			continue
		}
		name := key
		const marker = "node_modules/"
		if i := strings.LastIndex(key, marker); i >= 0 {
			name = key[i+len(marker):]
		}
		texts, err := readLicences(filepath.Join(frontend, filepath.FromSlash(key)))
		if err != nil {
			return nil, fmt.Errorf("npm package %s: %w", name, err)
		}
		if len(texts) == 0 {
			if name != "@wailsio/runtime" || len(wailsTexts) == 0 {
				return nil, fmt.Errorf("no licence file found for npm package %s", name)
			}
			for text := range wailsTexts {
				result.add(name, text)
			}
		}
		for _, text := range texts {
			result.add(name, text)
		}
	}
	return result, nil
}

func normalize(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

func render(all licences) ([]byte, int) {
	byText := make(map[string][]string)
	for name, texts := range all {
		for text := range texts {
			byText[text] = append(byText[text], name)
		}
	}
	texts := make([]string, 0, len(byText))
	for text, names := range byText {
		sort.Strings(names)
		texts = append(texts, text)
	}
	sort.Slice(texts, func(i, j int) bool {
		a, b := texts[i], texts[j]
		if byText[a][0] == byText[b][0] {
			return a < b
		}
		return byText[a][0] < byText[b][0]
	})
	var out strings.Builder
	out.WriteString(header)
	separator := strings.Repeat("=", 80)
	for _, text := range texts {
		fmt.Fprintf(&out, "\n%s\n%s\n", separator, strings.Join(byText[text], "\n"))
		if text != "" {
			fmt.Fprintf(&out, "\n%s\n", text)
		}
	}
	return []byte(out.String()), len(texts)
}
