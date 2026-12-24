package main

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"openrouting/internal/ledger"
	"openrouting/internal/ojson"
	"openrouting/internal/projects"
)

type RunInfo struct {
	ProjectID, ProjectName, Time, Kind, Backend, Model, Outcome, Status string
	Exit                                                                int
	Seconds                                                             float64
	TokenTotal                                                          int64
	TokenText                                                           string
	Fallbacks                                                           []string
	// Result is the run's one-word result: its STATUS, UNVERIFIED, or its failure class.
	Result string
	// Failure is why the run did not end in a plain DONE ("" when it did).
	Failure string
	// Verified is nil when no verification checks ran.
	Verified  *bool
	Checks    []RunCheck
	Citations []RunCitation
	Changes   []RunChange
}

// RunCheck is one verification check of a run.
type RunCheck struct {
	Suite, Command string
	Passed         bool
	Exit           *int
	Seconds        float64
	TimedOut       bool
	Error, Output  string
}

// RunCitation is one file:line the agent cited under EVIDENCE.
type RunCitation struct {
	Cite, Path string
	OK         bool
	Problem    string
}

// RunChange is one file the run changed.
type RunChange struct {
	Path, Status   string
	Added, Removed *int
	Preexisting    bool
}

type HistoryService struct{ dir func() string }

func (h *HistoryService) projectsDir() string {
	if h.dir != nil {
		return h.dir()
	}
	return projects.Dir()
}

func (h *HistoryService) Runs(projectID string) []RunInfo {
	base := h.projectsDir()
	entries, _ := os.ReadDir(base)
	runs := []RunInfo{}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || (projectID != "" && id != projectID) {
			continue
		}
		p := projects.Project{ID: id, Dir: filepath.Join(base, id)}
		p.Name = historyProjectName(p.Dir, id)
		for _, row := range ledger.Load([]string{p.RunsPath()}) {
			exit, _ := ojson.Int(row.Val("exit"))
			seconds, _ := ledger.Number(row.Val("seconds"))
			total, text := historyTokens(row.Obj("tokens"))
			fallbacks := make([]string, 0, len(row.List("fallbacks")))
			for _, value := range row.List("fallbacks") {
				if fallback, ok := value.(string); ok {
					fallbacks = append(fallbacks, fallback)
				}
			}
			info := RunInfo{
				ProjectID: id, ProjectName: p.Name, Time: row.Str("time"), Kind: row.Str("kind"),
				Backend: row.Str("backend"), Model: row.Str("model"), Outcome: row.Str("outcome"), Status: row.Str("status"),
				Exit: int(exit), Seconds: seconds, TokenTotal: total, TokenText: text, Fallbacks: fallbacks,
				Result: ledger.Result(row), Failure: ledger.Failure(row),
			}
			addEvidence(&info, row)
			runs = append(runs, info)
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Time > runs[j].Time })
	return runs
}

// addEvidence copies a ledger line's verification checks, citations and changes.
func addEvidence(info *RunInfo, row *ojson.Object) {
	if v, ok := row.Val("verified").(bool); ok {
		info.Verified = &v
	}
	optInt := func(v any) *int {
		if n, ok := ojson.Int(v); ok {
			i := int(n)
			return &i
		}
		return nil
	}
	for _, c := range row.Obj("verification").List("checks") {
		co, ok := c.(*ojson.Object)
		if !ok {
			continue
		}
		secs, _ := ledger.Number(co.Val("seconds"))
		timedOut, _ := co.Val("timed_out").(bool)
		passed, _ := co.Val("passed").(bool)
		info.Checks = append(info.Checks, RunCheck{Suite: co.Str("suite"), Command: co.Str("command"), Passed: passed,
			Exit: optInt(co.Val("exit")), Seconds: secs, TimedOut: timedOut, Error: co.Str("error"), Output: co.Str("output")})
	}
	ev := row.Obj("evidence")
	for _, c := range ev.List("citations") {
		co, ok := c.(*ojson.Object)
		if !ok {
			continue
		}
		okCite, _ := co.Val("ok").(bool)
		info.Citations = append(info.Citations, RunCitation{Cite: co.Str("cite"), Path: co.Str("path"), OK: okCite, Problem: co.Str("problem")})
	}
	for _, c := range ev.List("changes") {
		co, ok := c.(*ojson.Object)
		if !ok {
			continue
		}
		pre, _ := co.Val("preexisting").(bool)
		info.Changes = append(info.Changes, RunChange{Path: co.Str("path"), Status: co.Str("status"),
			Added: optInt(co.Val("added")), Removed: optInt(co.Val("removed")), Preexisting: pre})
	}
}

func historyTokens(tokens *ojson.Object) (int64, string) {
	if tokens == nil {
		return 0, ""
	}
	if total, ok := ojson.Int(tokens.Val("total")); ok {
		return total, formatHistoryCount(total) + " tokens"
	}
	var total int64
	var parts []string
	for _, part := range []struct{ key, label string }{
		{"input", "in"}, {"cache_read", "cache read"}, {"cache_write", "cache write"}, {"output", "out"},
	} {
		if n, ok := ojson.Int(tokens.Val(part.key)); ok {
			total += n
			parts = append(parts, formatHistoryCount(n)+" "+part.label)
		}
	}
	if cost, ok := ledger.Number(tokens.Val("cost_usd")); ok {
		parts = append(parts, "$"+strconv.FormatFloat(cost, 'f', -1, 64))
	}
	return total, strings.Join(parts, " \u00b7 ")
}

func formatHistoryCount(n int64) string {
	digits := strconv.FormatInt(n, 10)
	start := 0
	if digits[0] == '-' {
		start = 1
	}
	for i := len(digits) - 3; i > start; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func (h *HistoryService) Notes(projectID string) ([]string, error) {
	notes := []string{}
	p := h.historyProject(projectID)
	if p == nil {
		return notes, nil
	}
	text, err := projects.ReadText(p.MemoryPath())
	if os.IsNotExist(err) {
		return notes, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "- ") {
			notes = append(notes, line)
		}
	}
	return notes, nil
}

func (h *HistoryService) AddNote(projectID, note string) (string, error) {
	p := h.historyProject(projectID)
	if p == nil {
		return "", errors.New("unknown project")
	}
	p.Name = historyProjectName(p.Dir, p.ID)
	return projects.Remember(p, note)
}

func (h *HistoryService) historyProject(id string) *projects.Project {
	if id == "." || !filepath.IsLocal(id) || filepath.Base(id) != id {
		return nil
	}
	dir := filepath.Join(h.projectsDir(), id)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil
	}
	return &projects.Project{ID: id, Dir: dir}
}

func historyProjectName(dir, id string) string {
	data, err := os.ReadFile(filepath.Join(dir, "project.json"))
	if err == nil {
		if value, err := ojson.Decode(data); err == nil {
			if obj, ok := value.(*ojson.Object); ok && obj.Str("name") != "" {
				return obj.Str("name")
			}
		}
	}
	return id
}
