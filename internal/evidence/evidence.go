// Package evidence checks the EVIDENCE an agent gives with its STATUS report
// and records what a run changed in the working tree, so a claim can be
// traced to a file:line that exists or a diff that happened.
package evidence

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"openrouting/internal/ojson"
	"openrouting/internal/sh"
	"openrouting/internal/verify"
)

// MaxCitations caps how many citations one report gets checked.
const MaxCitations = 50

// Citation is one file:line (or file:start-end) the agent cited.
type Citation struct {
	Text  string // as written, e.g. internal/runner/runner.go:679
	Path  string // slash-separated, relative to the project root
	Start int
	End   int
	OK    bool
	// Problem says why the citation does not hold: missing file, line out of range, outside the project.
	Problem string
}

// Change is one file the run changed (or that was already changed before it).
type Change struct {
	Path        string
	Status      string // git status porcelain letters
	Added       *int   // nil for binary or unknown
	Removed     *int
	Preexisting bool // already changed before the run started
}

// Report is the evidence of one run.
type Report struct {
	HasSection bool // the reply had an EVIDENCE: line
	Citations  []Citation
	Changes    []Change
	GitOK      bool
}

// Bad is the citations that do not hold.
func (r *Report) Bad() []Citation {
	var out []Citation
	for _, c := range r.Citations {
		if !c.OK {
			out = append(out, c)
		}
	}
	return out
}

var (
	sectionStartRE = regexp.MustCompile(`(?im)^[^A-Za-z0-9\n]*EVIDENCE[^A-Za-z0-9:\n]*:`)
	sectionEndRE   = regexp.MustCompile(`(?im)^[^A-Za-z0-9\n]*(ASSUMPTIONS|BLOCKERS|STATUS)[^A-Za-z0-9:\n]*:`)
	// path:line, path:start-end, or path#Lline / path#Lstart-Lend. The path
	// needs a file extension so words like "STATUS:1" are not taken as citations.
	citeRE = regexp.MustCompile(`([A-Za-z]:[\\/])?([A-Za-z0-9_.@+\-~/\\]*[A-Za-z0-9_\-]\.[A-Za-z0-9]{1,10})(?::(\d+)(?:[-–](\d+))?|#L(\d+)(?:-L?(\d+))?)`)
)

// Section is the text of the EVIDENCE part of a report (after "EVIDENCE:", up
// to ASSUMPTIONS:, BLOCKERS: or another STATUS:), and whether there is one.
// The last EVIDENCE line wins, as the report comes at the end.
func Section(text string) (string, bool) {
	locs := sectionStartRE.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return "", false
	}
	rest := text[locs[len(locs)-1][1]:]
	if end := sectionEndRE.FindStringIndex(rest); end != nil {
		rest = rest[:end[0]]
	}
	return strings.TrimSpace(strings.TrimLeft(rest, "*_` \t")), true
}

// Citations finds the file:line citations in text, in order and without repeats.
func Citations(text string) []Citation {
	var out []Citation
	seen := map[string]bool{}
	for _, m := range citeRE.FindAllStringSubmatch(text, -1) {
		if len(out) >= MaxCitations {
			break
		}
		path := m[1] + m[2]
		startText, endText := m[3], m[4]
		if startText == "" {
			startText, endText = m[5], m[6]
		}
		start, err := strconv.Atoi(startText)
		if err != nil || start < 1 {
			continue
		}
		end := start
		if endText != "" {
			if e, err := strconv.Atoi(endText); err == nil && e >= start {
				end = e
			}
		}
		if strings.Contains(path, "://") || strings.HasPrefix(path, "//") {
			continue
		}
		key := path + ":" + strconv.Itoa(start) + "-" + strconv.Itoa(end)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Citation{Text: m[0], Path: path, Start: start, End: end})
	}
	return out
}

// Check resolves each citation against root: the file must exist inside root
// and have at least End lines. Relative paths are taken from root.
func Check(cites []Citation, root string) []Citation {
	lines := map[string]int{}
	for i := range cites {
		c := &cites[i]
		p := filepath.FromSlash(strings.ReplaceAll(c.Path, `\`, "/"))
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, p)
		}
		p = filepath.Clean(p)
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			c.Problem = "outside the project"
			continue
		}
		c.Path = filepath.ToSlash(rel)
		n, ok := lines[p]
		if !ok {
			n = countLines(p)
			lines[p] = n
		}
		switch {
		case n < 0:
			c.Problem = "no such file"
		case c.End > n:
			c.Problem = "line " + strconv.Itoa(c.End) + " is past the end (" + strconv.Itoa(n) + " lines)"
		default:
			c.OK = true
		}
	}
	return cites
}

// countLines is the file's line count, or -1 when it is missing or a folder.
func countLines(path string) int {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return -1
	}
	f, err := os.Open(path)
	if err != nil {
		return -1
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
	}
	return n
}

// Snapshot is the set of paths changed in the working tree, for telling a
// run's own changes from earlier ones. ok is false when git fails.
func Snapshot(root string) (map[string]bool, bool) {
	changes, ok := verify.Changed(root)
	set := map[string]bool{}
	for _, c := range changes {
		set[c.Path] = true
	}
	return set, ok
}

// Changes lists the working tree's changes against HEAD with line counts;
// paths in before are marked Preexisting.
func Changes(root string, before map[string]bool) ([]Change, bool) {
	status, ok := verify.Changed(root)
	if !ok {
		return []Change{}, false
	}
	counts := numstat(root)
	out := make([]Change, 0, len(status))
	for _, s := range status {
		c := Change{Path: s.Path, Status: s.Status, Preexisting: before[s.Path]}
		if n, has := counts[s.Path]; has {
			c.Added, c.Removed = n[0], n[1]
		} else if s.Status == "??" {
			if lines := countLines(filepath.Join(root, filepath.FromSlash(s.Path))); lines >= 0 {
				zero := 0
				c.Added, c.Removed = &lines, &zero
			}
		}
		out = append(out, c)
	}
	return out, true
}

// numstat is `git diff --numstat HEAD`: added and removed lines per path
// (nil for binary files). Without a HEAD (a new repo) it is empty.
func numstat(root string) map[string][2]*int {
	out := map[string][2]*int{}
	res, err := sh.Run([]string{"git", "diff", "--numstat", "-z", "HEAD"}, root, nil, 60*time.Second)
	if err != nil || res.RC != 0 {
		return out
	}
	parts := strings.Split(res.Stdout, "\x00")
	for i := 0; i < len(parts); i++ {
		f := strings.SplitN(parts[i], "\t", 3)
		if len(f) < 3 {
			continue
		}
		path := f[2]
		if path == "" && i+2 < len(parts) { // a rename: old and new paths follow
			path = parts[i+2]
			i += 2
		}
		out[path] = [2]*int{atoi(f[0]), atoi(f[1])}
	}
	return out
}

func atoi(s string) *int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return nil
	}
	return &n
}

// Gather builds the report for a reply: its EVIDENCE citations checked
// against root, and the working tree's changes (before marks earlier ones).
func Gather(text, root string, before map[string]bool, withChanges bool) *Report {
	r := &Report{Citations: []Citation{}, Changes: []Change{}}
	sec, has := Section(text)
	r.HasSection = has
	if has {
		r.Citations = Check(Citations(sec), root)
	}
	if withChanges {
		r.Changes, r.GitOK = Changes(root, before)
	}
	return r
}

// JSON is the report for the run ledger.
func (r *Report) JSON() *ojson.Object {
	o := ojson.NewObject()
	o.Set("section", r.HasSection)
	cites := []any{}
	for _, c := range r.Citations {
		co := ojson.NewObject()
		co.Set("cite", c.Text)
		co.Set("path", c.Path)
		co.Set("start", c.Start)
		co.Set("end", c.End)
		co.Set("ok", c.OK)
		if c.Problem != "" {
			co.Set("problem", c.Problem)
		}
		cites = append(cites, co)
	}
	o.Set("citations", cites)
	o.Set("bad_citations", len(r.Bad()))
	if r.GitOK {
		changes := []any{}
		added, removed := 0, 0
		for _, c := range r.Changes {
			co := ojson.NewObject()
			co.Set("path", c.Path)
			co.Set("status", c.Status)
			co.Set("added", intOrNil(c.Added))
			co.Set("removed", intOrNil(c.Removed))
			if c.Preexisting {
				co.Set("preexisting", true)
			} else {
				if c.Added != nil {
					added += *c.Added
				}
				if c.Removed != nil {
					removed += *c.Removed
				}
			}
			changes = append(changes, co)
		}
		o.Set("changes", changes)
		o.Set("lines_added", added)
		o.Set("lines_removed", removed)
	}
	return o
}

func intOrNil(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// Summary is one line about the evidence, e.g.
// "evidence: 3 citations, 1 does not hold; 2 files changed (+10 -4)".
func (r *Report) Summary() string {
	var parts []string
	switch {
	case !r.HasSection:
		parts = append(parts, "no EVIDENCE line in the report")
	case len(r.Citations) == 0:
		parts = append(parts, "no file:line citations")
	default:
		s := plural(len(r.Citations), "citation")
		if bad := len(r.Bad()); bad > 0 {
			s += ", " + strconv.Itoa(bad) + " not found"
		} else {
			s += ", all found"
		}
		parts = append(parts, s)
	}
	if r.GitOK {
		n, added, removed := 0, 0, 0
		for _, c := range r.Changes {
			if c.Preexisting {
				continue
			}
			n++
			if c.Added != nil {
				added += *c.Added
			}
			if c.Removed != nil {
				removed += *c.Removed
			}
		}
		if n == 0 {
			parts = append(parts, "no files changed")
		} else {
			parts = append(parts, plural(n, "file")+" changed (+"+strconv.Itoa(added)+" -"+strconv.Itoa(removed)+")")
		}
	}
	return "evidence: " + strings.Join(parts, "; ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
