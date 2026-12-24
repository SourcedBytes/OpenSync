package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"openrouting/internal/py"
	"openrouting/internal/sh"
)

// GraphFile is where graphify writes the graph, relative to the repo root.
const GraphFile = "graphify-out/graph.json"

// Signals is structured evidence from the code graph for routing: how far a
// brief's code reaches. It never authorizes anything; preflight only uses it
// to size a task, and only when the graph is fresh.
type Signals struct {
	Seeds         int  `json:"seeds"`         // graph nodes the brief points at
	Files         int  `json:"files"`         // files within two hops of the seeds
	Packages      int  `json:"packages"`      // their folders
	Relationships int  `json:"relationships"` // edges among the reached nodes
	MaxDepth      int  `json:"max_depth"`     // longest chain of dependents (capped at 4)
	Communities   int  `json:"communities"`   // graph communities reached
	Fresh         bool `json:"fresh"`
	// Provenance: which graph, built when, at which commit, and why it is stale.
	Path    string `json:"path"`
	Built   string `json:"built"`
	Commit  string `json:"commit"`
	Stale   string `json:"stale,omitempty"`
	Changed int    `json:"changed_since"` // files changed after the graph was built
}

// MaxDepthCap bounds the dependents chain that MaxDepth reports.
const MaxDepthCap = 4

type node struct {
	id, label, file string
	community       string
}

type edge struct{ from, to int }

// loaded is a parsed graph: graphify writes NetworkX node-link JSON
// ({"nodes": [...], "links" or "edges": [...]}); attribute names vary between
// versions, so file and community are read from the usual candidates.
type loaded struct {
	nodes []node
	edges []edge
	attrs map[string]any
}

func str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := m[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return ""
}

var locSuffix = regexp.MustCompile(`(:\d+)+$|#L\d+(-L?\d+)?$`)

func normFile(f string) string {
	f = locSuffix.ReplaceAllString(strings.ReplaceAll(f, `\`, "/"), "")
	return strings.TrimPrefix(f, "./")
}

// Load parses a graph.json.
func Load(file string) (*loaded, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Graph map[string]any   `json:"graph"`
		Nodes []map[string]any `json:"nodes"`
		Links []map[string]any `json:"links"`
		Edges []map[string]any `json:"edges"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("graph.json is not valid JSON: %w", err)
	}
	g := &loaded{attrs: raw.Graph}
	index := map[string]int{}
	for _, n := range raw.Nodes {
		id := str(n, "id")
		if id == "" {
			continue
		}
		index[id] = len(g.nodes)
		g.nodes = append(g.nodes, node{
			id:        id,
			label:     str(n, "label", "name"),
			file:      normFile(str(n, "source_file", "file", "path", "source_location", "source")),
			community: str(n, "community", "community_id", "cluster"),
		})
	}
	links := raw.Links
	if len(links) == 0 {
		links = raw.Edges
	}
	for _, l := range links {
		a, okA := index[str(l, "source", "from")]
		b, okB := index[str(l, "target", "to")]
		if okA && okB && a != b {
			g.edges = append(g.edges, edge{a, b})
		}
	}
	return g, nil
}

var identRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{3,}`)

// seeds are the nodes in the named files, plus nodes whose label is an
// identifier the brief uses (case-sensitive, at least 4 characters).
func (g *loaded) seeds(brief string, files []string) []int {
	want := map[string]bool{}
	for _, f := range files {
		want[strings.TrimSuffix(normFile(f), "/")] = true
	}
	words := map[string]bool{}
	for _, w := range identRE.FindAllString(brief, -1) {
		words[w] = true
	}
	var out []int
	for i, n := range g.nodes {
		hit := n.file != "" && (want[n.file] || want[path.Dir(n.file)])
		if !hit && n.label != "" {
			label := strings.TrimSuffix(n.label, "()")
			if j := strings.LastIndexAny(label, "./"); j >= 0 {
				label = label[j+1:]
			}
			hit = words[label] && !commonWord[strings.ToLower(label)]
		}
		if hit {
			out = append(out, i)
		}
	}
	return out
}

var commonWord = map[string]bool{"task": true, "done": true, "when": true, "budget": true, "evidence": true,
	"required": true, "test": true, "tests": true, "file": true, "files": true, "main": true, "init": true,
	"string": true, "error": true, "data": true, "with": true, "from": true, "this": true, "that": true}

// Measure computes the signals for a brief over the graph.
func (g *loaded) Measure(brief string, files []string) Signals {
	s := Signals{}
	seeds := g.seeds(brief, files)
	s.Seeds = len(seeds)
	if len(seeds) == 0 {
		return s
	}
	adj := make([][]int, len(g.nodes))
	dependents := make([][]int, len(g.nodes)) // edges into a node: who uses it
	for _, e := range g.edges {
		adj[e.from] = append(adj[e.from], e.to)
		adj[e.to] = append(adj[e.to], e.from)
		dependents[e.to] = append(dependents[e.to], e.from)
	}
	reached := map[int]bool{}
	frontier := seeds
	for _, sd := range seeds {
		reached[sd] = true
	}
	for hop := 0; hop < 2; hop++ {
		var next []int
		for _, n := range frontier {
			for _, m := range adj[n] {
				if !reached[m] {
					reached[m] = true
					next = append(next, m)
				}
			}
		}
		frontier = next
	}
	files2, pkgs, comms := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for n := range reached {
		if f := g.nodes[n].file; f != "" {
			files2[f] = true
			pkgs[path.Dir(f)] = true
		}
		if c := g.nodes[n].community; c != "" {
			comms[c] = true
		}
	}
	for _, e := range g.edges {
		if reached[e.from] && reached[e.to] {
			s.Relationships++
		}
	}
	s.Files, s.Packages, s.Communities = len(files2), len(pkgs), len(comms)

	// Longest chain of dependents from any seed, breadth first, capped.
	seen := map[int]bool{}
	level := seeds
	for _, sd := range seeds {
		seen[sd] = true
	}
	for s.MaxDepth < MaxDepthCap {
		var next []int
		for _, n := range level {
			for _, m := range dependents[n] {
				if !seen[m] {
					seen[m] = true
					next = append(next, m)
				}
			}
		}
		if len(next) == 0 {
			break
		}
		s.MaxDepth++
		level = next
	}
	return s
}

// Provenance fills in where the graph came from and whether it is fresh: it
// is stale when the repo's last commit is newer than the graph, or a file
// changed in the working tree after it was built.
func Provenance(root string, s *Signals) {
	file := filepath.Join(root, filepath.FromSlash(GraphFile))
	s.Path = GraphFile
	info, err := os.Stat(file)
	if err != nil {
		s.Stale = "no graph"
		return
	}
	built := info.ModTime()
	s.Built = built.UTC().Format(time.RFC3339)
	head, err := sh.Run([]string{"git", "log", "-1", "--format=%h %ct"}, root, nil, 30*time.Second)
	if err != nil || head.RC != 0 {
		s.Stale = "not a Git repo, so freshness is unknown"
		return
	}
	parts := strings.Fields(py.Strip(head.Stdout))
	if len(parts) == 2 {
		s.Commit = parts[0]
		if ct, err := strconv.ParseInt(parts[1], 10, 64); err == nil && time.Unix(ct, 0).After(built.Add(time.Second)) {
			s.Stale = "the last commit is newer than the graph"
		}
	}
	status, err := sh.Run([]string{"git", "status", "--porcelain", "-z", "--untracked-files=all"}, root, nil, 30*time.Second)
	if err == nil && status.RC == 0 {
		for _, entry := range strings.Split(status.Stdout, "\x00") {
			if len(entry) < 4 {
				continue
			}
			p := entry[3:]
			if strings.HasPrefix(p, "graphify-out/") {
				continue
			}
			if fi, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil && fi.ModTime().After(built) {
				s.Changed++
			}
		}
	}
	if s.Changed > 0 && s.Stale == "" {
		s.Stale = fmt.Sprintf("%d files changed after the graph was built", s.Changed)
	}
	s.Fresh = s.Stale == ""
}

// ForBrief reads the repo's graph, if there is one, and measures the brief
// against it. It never builds or refreshes the graph. ok is false without one.
func ForBrief(root, brief string, files []string) (Signals, bool, error) {
	file := filepath.Join(root, filepath.FromSlash(GraphFile))
	if _, err := os.Stat(file); err != nil {
		return Signals{}, false, nil
	}
	g, err := Load(file)
	if err != nil {
		return Signals{}, false, err
	}
	s := g.Measure(brief, files)
	Provenance(root, &s)
	return s, true, nil
}

// ProvenanceLine is a one-line note for the prompt's graph section.
func ProvenanceLine(s Signals) string {
	parts := []string{"graph built " + s.Built}
	if s.Commit != "" {
		parts = append(parts, "repo at commit "+s.Commit)
	}
	if s.Fresh {
		parts = append(parts, "fresh")
	} else {
		parts = append(parts, "stale: "+s.Stale)
	}
	return "_" + strings.Join(parts, "; ") + "_"
}

// SortedFiles is for tests and debugging: the files a graph knows.
func (g *loaded) SortedFiles() []string {
	set := map[string]bool{}
	for _, n := range g.nodes {
		if n.file != "" {
			set[n.file] = true
		}
	}
	var out []string
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}
