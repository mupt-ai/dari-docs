// Package report scores a docs check's trials, before and after the docs change, and writes the
// pull request comment.
package report

import (
	"cmp"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/mupt-ai/dari-docs/internal/selfbench"
)

// Side is one arm of a docs check.
type Side int

const (
	Before Side = iota
	After
)

// Outcome is one configuration's latest trial of one task on one side.
type Outcome struct {
	Scored  bool
	Passed  bool
	Error   string
	Why     string
	CostUSD *float64
}

// Row is one configuration's results: a model on a harness.
type Row struct {
	Model   string
	Harness string
	// Outcomes by task, for each side.
	Before map[string]Outcome
	After  map[string]Outcome
}

func (r Row) name() string { return r.Model + " · " + r.Harness }

// Tally counts a side's scored and passing tasks among tasks.
func tally(outcomes map[string]Outcome, tasks []string) (passed, scored int, cost float64, priced bool) {
	priced = true
	for _, t := range tasks {
		o := outcomes[t]
		if !o.Scored {
			continue
		}
		scored++
		if o.Passed {
			passed++
		}
		if o.CostUSD != nil {
			cost += *o.CostUSD
		} else {
			priced = false
		}
	}
	return passed, scored, cost, priced && scored > 0
}

// pairedTasks excludes unscored and missing trials on either side.
func (r Row) pairedTasks(tasks []string) []string {
	var paired []string
	for _, task := range tasks {
		if r.Before[task].Scored && r.After[task].Scored {
			paired = append(paired, task)
		}
	}
	return paired
}

// Flip is a task whose result changed with the docs.
type Flip struct {
	Task  string
	Row   string
	Why   string
	Fixed bool
}

// Report is a whole docs check.
type Report struct {
	Tasks []string
	Rows  []Row
	// Failed are tasks the docs ablations could not build, with why.
	Unbuilt   map[string]string
	RunErrors []string
}

func validScore(score *float64) bool { return score != nil && *score >= 0 && *score <= 1 }

// Match SelfBench eligibleTrial and trialScore. Older self-hosted deployments
// can omit identity verification and pricing, but missing scores never count.
func outcome(t selfbench.Trial, docs bool) Outcome {
	score := t.Rewards["reward"]
	if t.Rubric != nil && validScore(t.Rubric.Score) {
		score = t.Rubric.Score
	}
	o := Outcome{CostUSD: t.APICostUSD}
	switch {
	case t.Error != "":
		o.Error = t.Error
	case t.Status != "completed":
		o.Error = "the trial errored"
	case !validScore(score):
		o.Error = "the trial returned no valid score"
	case docs && t.ModelVerified != nil && !*t.ModelVerified:
		o.Error = "the model did not match"
	case docs && t.CyberBlocked:
		// A provider block can happen before the first priced, verified call.
		if *score != 0 {
			o.Error = "invalid score for a blocked trial"
		}
	case docs && t.ModelVerified == nil:
		o.Error = "the model was not verified"
	case docs && (o.CostUSD == nil || *o.CostUSD < 0 || math.IsNaN(*o.CostUSD) || math.IsInf(*o.CostUSD, 0)):
		o.Error = "missing or invalid API cost"
	}
	if o.Error != "" {
		return o
	}
	o.Scored = true
	o.Passed = *score == 1
	if t.Rubric != nil {
		o.Passed = t.Rubric.Passed
	}
	if t.FailureSummary != nil {
		o.Why = t.FailureSummary.Text
	}
	return o
}

// A condition identifies the side, not the setting. Never pair by a friendly
// label alone: two catalog entries can share one.
func setting(e selfbench.Evaluation) (key, label string) {
	label = cmp.Or(e.ModelLabel, e.ModelName, e.Model)
	id := cmp.Or(e.Model, e.ModelName, label)
	if e.Model == "custom" && e.ModelName != "" {
		id = e.ModelName
	}
	level := cmp.Or(e.Thinking, "default")
	key = strings.Join([]string{id, level, e.Router.ID, e.Subagent.CatalogID}, "\x00")
	if level != "default" {
		label += " (" + level + ")"
	}
	if e.Router.ID != "" {
		label += " · " + e.Router.ID
	}
	if e.Subagent.CatalogID != "" {
		label += " + " + e.Subagent.CatalogID
	}
	return key, label
}

// Build groups evaluations' trials into rows. sideOf says which side an evaluation ran, or false
// for one this check didn't start.
func Build(tasks []selfbench.TaskRef, evaluations []selfbench.Evaluation, sideOf func(selfbench.Evaluation) (Side, bool), docs bool) Report {
	r := Report{Unbuilt: map[string]string{}}
	for _, t := range tasks {
		r.Tasks = append(r.Tasks, t.String())
	}
	sort.Strings(r.Tasks)
	rows := map[string]*Row{}
	var order []string
	for _, e := range evaluations {
		side, ok := sideOf(e)
		if !ok {
			continue
		}
		identity, model := setting(e)
		if e.Error != "" || e.Status == "failed" {
			reason := cmp.Or(e.Error, "evaluation failed")
			r.RunErrors = append(r.RunErrors, fmt.Sprintf("%s, evaluation %s: %s", model, e.ID, firstLine(reason)))
		}
		for _, t := range e.Trials {
			if t.Status != "completed" && t.Status != "failed" {
				continue
			}
			key := identity + "\x00" + t.Harness
			row := rows[key]
			if row == nil {
				row = &Row{Model: model, Harness: t.Harness, Before: map[string]Outcome{}, After: map[string]Outcome{}}
				rows[key] = row
				order = append(order, key)
			}
			o := outcome(t, docs)
			// Later trials of a task (retries) replace earlier ones.
			ref := selfbench.TaskRef{RunID: t.RunID, TaskID: t.TaskID}.String()
			if side == Before {
				row.Before[ref] = o
			} else {
				row.After[ref] = o
			}
		}
	}
	sort.Strings(order)
	labels := map[string]int{}
	for _, key := range order {
		labels[rows[key].name()]++
	}
	for _, key := range order {
		row := rows[key]
		if labels[row.name()] > 1 {
			id, _, _ := strings.Cut(key, "\x00")
			row.Model += " [" + id + "]"
		}
		r.Rows = append(r.Rows, *row)
	}
	return r
}

// Flips are the tasks that changed, regressions first.
func (r Report) Flips() []Flip {
	var flips []Flip
	for _, row := range r.Rows {
		for _, t := range r.Tasks {
			b, a := row.Before[t], row.After[t]
			if !b.Scored || !a.Scored || b.Passed == a.Passed {
				continue
			}
			why := a.Why
			if a.Passed {
				why = b.Why
			}
			flips = append(flips, Flip{Task: t, Row: row.name(), Why: why, Fixed: a.Passed})
		}
	}
	sort.SliceStable(flips, func(i, j int) bool { return !flips[i].Fixed && flips[j].Fixed })
	return flips
}

// Regressed reports whether any task passed before the change and failed after.
func (r Report) Regressed() bool {
	for _, f := range r.Flips() {
		if !f.Fixed {
			return true
		}
	}
	return false
}

// StillFailing are tasks that fail on both sides: what the docs still don't get readers through.
func (r Report) StillFailing() []Flip {
	var out []Flip
	for _, row := range r.Rows {
		for _, t := range r.Tasks {
			b, a := row.Before[t], row.After[t]
			if b.Scored && a.Scored && !b.Passed && !a.Passed {
				out = append(out, Flip{Task: t, Row: row.name(), Why: a.Why})
			}
		}
	}
	return out
}

// Errors are trials that errored instead of being scored.
func (r Report) Errors() []string {
	out := append([]string(nil), r.RunErrors...)
	for _, row := range r.Rows {
		for _, t := range r.Tasks {
			for _, side := range []struct {
				name string
				o    Outcome
			}{{"before", row.Before[t]}, {"after", row.After[t]}} {
				if side.o.Error != "" {
					out = append(out, fmt.Sprintf("%s, %s, %s: %s", t, row.name(), side.name, firstLine(side.o.Error)))
				}
			}
		}
	}
	return out
}

// Context is what the comment says about where the check ran.
type Context struct {
	Paths         []string
	Skipped       []string
	ComparisonURL string
	Head          string
}

// Markdown renders the finished check.
func (r Report) Markdown(c Context) string {
	var b strings.Builder
	paired := 0
	for _, row := range r.Rows {
		paired += len(row.pairedTasks(r.Tasks))
	}
	expected := len(r.Rows) * len(r.Tasks)
	verdict := "No change in results"
	switch {
	case paired == 0:
		verdict = "Inconclusive: no scored before/after pairs"
	case r.Regressed():
		verdict = "⚠️ The docs change made some tasks fail"
	case len(r.Flips()) > 0:
		verdict = "✅ The docs change fixed some tasks"
	case paired < expected || len(r.Unbuilt) > 0 || len(r.RunErrors) > 0:
		verdict = "Inconclusive: no changes in the scored pairs, but some results are missing"
	}
	fmt.Fprintf(&b, "### dari-docs: %s\n\n", verdict)
	fmt.Fprintf(&b, "This check compared the docs before the change and as of %s. %d of %d before/after pairs were scored, across %d %s.\n\n", code(short(c.Head)), paired, expected, len(r.Tasks), plural(len(r.Tasks), "task", "tasks"))
	if len(r.Rows) == 0 {
		b.WriteString("No trial finished, so there is nothing to compare.\n")
	} else {
		b.WriteString("| Model · Harness | Before | After | Change (paired) | Cost before → after |\n| --- | --- | --- | --- | --- |\n")
		for _, row := range r.Rows {
			bp, bs, bc, bpriced := tally(row.Before, r.Tasks)
			ap, as, ac, apriced := tally(row.After, r.Tasks)
			matched := row.pairedTasks(r.Tasks)
			mbp, mbs, _, _ := tally(row.Before, matched)
			matchedAfter, mas, _, _ := tally(row.After, matched)
			fmt.Fprintf(&b, "| %s | %d/%d | %d/%d | %s | %s → %s |\n", row.name(), bp, bs, ap, as, delta(mbp, mbs, matchedAfter, mas), usd(bc, bpriced), usd(ac, apriced))
		}
		b.WriteString("\n")
	}
	if flips := r.Flips(); len(flips) > 0 {
		b.WriteString("**Changed results**\n\n")
		for _, f := range flips {
			mark := "❌ now fails"
			if f.Fixed {
				mark = "✅ now passes"
			}
			fmt.Fprintf(&b, "- %s %s on %s", mark, code(f.Task), f.Row)
			if f.Why != "" {
				fmt.Fprintf(&b, ": %s", oneLine(f.Why))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if still := r.StillFailing(); len(still) > 0 {
		fmt.Fprintf(&b, "<details><summary>Failing before and after (%d)</summary>\n\n", len(still))
		for _, f := range still {
			fmt.Fprintf(&b, "- %s on %s", code(f.Task), f.Row)
			if f.Why != "" {
				fmt.Fprintf(&b, ": %s", oneLine(f.Why))
			}
			b.WriteString("\n")
		}
		b.WriteString("\n</details>\n\n")
	}
	if errs := r.Errors(); len(errs) > 0 {
		fmt.Fprintf(&b, "<details><summary>Unscored trials and evaluation errors (%d)</summary>\n\n", len(errs))
		for _, e := range errs {
			fmt.Fprintf(&b, "- %s\n", e)
		}
		b.WriteString("\n</details>\n\n")
	}
	if len(r.Unbuilt) > 0 {
		fmt.Fprintf(&b, "<details><summary>Tasks left out (%d)</summary>\n\n", len(r.Unbuilt))
		keys := make([]string, 0, len(r.Unbuilt))
		for k := range r.Unbuilt {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "- %s: %s\n", code(k), oneLine(r.Unbuilt[k]))
		}
		b.WriteString("\n</details>\n\n")
	}
	b.WriteString(Footer(c))
	return b.String()
}

// Footer lists the changed docs and links the comparison.
func Footer(c Context) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<details><summary>Changed docs (%d)</summary>\n\n", len(c.Paths))
	for _, p := range c.Paths {
		fmt.Fprintf(&b, "- %s\n", code(p))
	}
	for _, p := range c.Skipped {
		fmt.Fprintf(&b, "- %s (skipped: not a regular file)\n", code(p))
	}
	b.WriteString("\n</details>\n\n")
	if c.ComparisonURL != "" {
		fmt.Fprintf(&b, "[Open the comparison in SelfBench](%s) for transcripts and costs.\n", c.ComparisonURL)
	}
	return b.String()
}

func delta(bp, bs, ap, as int) string {
	if bs == 0 || as == 0 {
		return "–"
	}
	d := float64(ap)/float64(as)*100 - float64(bp)/float64(bs)*100
	switch {
	case d > 0.05:
		return fmt.Sprintf("+%.0f pts", d)
	case d < -0.05:
		return fmt.Sprintf("%.0f pts", d)
	}
	return "0"
}

func usd(v float64, priced bool) string {
	if !priced {
		return "–"
	}
	return fmt.Sprintf("$%.2f", v)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func code(s string) string { return "`" + strings.ReplaceAll(s, "`", "'") + "`" }

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return oneLine(line)
}

// oneLine keeps a model's explanation to one list item.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400]) + "…"
	}
	return s
}
