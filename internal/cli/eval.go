package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"openrouting/internal/evalset"
	"openrouting/internal/projects"
	"openrouting/internal/semantic"
)

func (a *app) evalCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "eval",
		Short: "check and score the routing evaluation dataset",
		Long: "The routing evaluation dataset is a JSON Lines file of real, anonymized briefs labelled\n" +
			"with kind, complexity, risk, model tier, verification suites and outcome. Every routing\n" +
			"change is scored against it. By default it is " + evalset.FileName + " in the project's\n" +
			"knowledge folder (`openroute project path`).",
	}
	check := &cobra.Command{
		Use:   "check [FILE]",
		Short: "validate the dataset and count its labels",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			file := ""
			if len(args) == 1 {
				file = args[0]
			}
			return a.do(func() (int, error) { return cmdEvalCheck(a.cwd(), file) })
		},
	}
	var showAll bool
	routing := &cobra.Command{
		Use:   "routing [FILE]",
		Short: "score preflight against the dataset's labels",
		Long: "Run preflight on every case (no model is called) and compare its complexity, risk, tier\n" +
			"and verification suites with the labels. Cases are sized against this project's files.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			file := ""
			if len(args) == 1 {
				file = args[0]
			}
			return a.do(func() (int, error) { return cmdEvalRouting(a.cwd(), file, showAll) })
		},
	}
	routing.Flags().BoolVar(&showAll, "all", false, "list every case, not only the mismatches")
	cmd.AddCommand(check, routing)
	return cmd
}

// evalPath is the dataset file: the given one, or the project's default.
func evalPath(cwd, file string) (string, error) {
	if file != "" {
		if filepath.IsAbs(file) {
			return file, nil
		}
		return filepath.Join(cwd, file), nil
	}
	p, err := projects.Resolve(cwd, false)
	if err != nil {
		return "", err
	}
	return filepath.Join(p.Dir, evalset.FileName), nil
}

func loadEval(cwd, file string) ([]evalset.Case, string, int) {
	path, err := evalPath(cwd, file)
	if err != nil {
		errf("%v", err)
		return nil, "", 1
	}
	cases, err := evalset.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		errf("no routing dataset at %s; write one (see `openroute eval --help`)", path)
		return nil, path, 2
	}
	if err != nil {
		errf("%s:\n%s", path, indent(err.Error()))
		return nil, path, 2
	}
	if len(cases) == 0 {
		errf("%s has no cases", path)
		return nil, path, 2
	}
	return cases, path, 0
}

func indent(s string) string {
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

func cmdEvalCheck(cwd, file string) (int, error) {
	cases, path, code := loadEval(cwd, file)
	if code != 0 {
		return code, nil
	}
	s := evalset.Summarize(cases)
	out("%s: %d cases", path, s.Cases)
	out("  kinds:      %s", evalset.Line(s.Kinds, nil))
	out("  complexity: %s", evalset.Line(s.Complexity, evalset.Levels))
	out("  risk:       %s", evalset.Line(s.Risk, evalset.Levels))
	out("  tier:       %s", evalset.Line(s.Tier, evalset.Tiers))
	out("  outcome:    %s", evalset.Line(s.Outcome, evalset.Outcomes))
	if len(s.Unlabelled) > 0 {
		out("  unlabelled: %s", evalset.Line(s.Unlabelled, []string{"complexity", "risk", "tier", "verification", "outcome"}))
	}
	return 0, nil
}

type labelScore struct{ right, labelled int }

func (s labelScore) String() string {
	if s.labelled == 0 {
		return "no labels"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", s.right, s.labelled, 100*float64(s.right)/float64(s.labelled))
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := map[string]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			return false
		}
	}
	return true
}

func cmdEvalRouting(cwd, file string, showAll bool) (int, error) {
	cases, path, code := loadEval(cwd, file)
	if code != 0 {
		return code, nil
	}
	project, cfg, err := projectAndConfig(cwd, false)
	if err != nil {
		return 1, err
	}
	var cx, rk, tier, ver labelScore
	under, over := 0, 0
	tierIdx := map[string]int{}
	for i, t := range evalset.Tiers {
		tierIdx[t] = i
	}
	sem := semanticIndex(project, cfg, cwd)
	if file != "" && sem != nil {
		// Score against the dataset being evaluated, one case left out at a time.
		docs := make([]semantic.Doc, 0, len(cases))
		for _, c := range cases {
			docs = append(docs, semantic.Doc{ID: c.ID, Kind: c.Kind, Text: c.Brief, Complexity: c.Complexity, Risk: c.Risk, Tier: c.Tier})
		}
		sem.index = semantic.Build(docs)
	}
	out("%s: %d cases", path, len(cases))
	if sem != nil {
		out("semantic routing on: each case is scored without itself in the index")
	}
	for _, c := range cases {
		if !cfg.Obj("kinds").Has(c.Kind) {
			out("  %-24s skipped: unknown kind '%s'", c.ID, c.Kind)
			continue
		}
		r := preflightWith(project, cfg, cwd, c.Kind, c.Brief, sem, c.ID)
		var wrong []string
		check := func(s *labelScore, name, want, got string) {
			if want == "" {
				return
			}
			s.labelled++
			if want == got {
				s.right++
			} else {
				wrong = append(wrong, fmt.Sprintf("%s %s, want %s", name, got, want))
			}
		}
		check(&cx, "complexity", c.Complexity, r.Complexity)
		check(&rk, "risk", c.Risk, r.Risk)
		check(&tier, "tier", c.Tier, r.Tier)
		if c.Tier != "" && c.Tier != r.Tier {
			if tierIdx[r.Tier] < tierIdx[c.Tier] {
				under++
			} else {
				over++
			}
		}
		if c.Verification != nil {
			ver.labelled++
			if sameSet(c.Verification, r.Verification) {
				ver.right++
			} else {
				wrong = append(wrong, fmt.Sprintf("verification [%s], want [%s]", strings.Join(r.Verification, ", "), strings.Join(c.Verification, ", ")))
			}
		}
		switch {
		case len(wrong) > 0:
			out("  %-24s MISS  %s", c.ID, strings.Join(wrong, "; "))
		case showAll:
			out("  %-24s ok    %s/%s -> %s (%.2f)", c.ID, r.Complexity, r.Risk, r.Tier, r.Confidence)
		}
	}
	out("complexity:   %s", cx)
	out("risk:         %s", rk)
	out("tier:         %s; %d too cheap, %d too strong", tier, under, over)
	out("verification: %s", ver)
	return 0, nil
}
