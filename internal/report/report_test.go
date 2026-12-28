package report

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mupt-ai/dari-docs/internal/selfbench"
)

func TestMarkdownDistinguishesMissingPairsFromNoChange(t *testing.T) {
	pass := Outcome{Scored: true, Passed: true}
	failed := Outcome{Error: "installer TLS error"}
	for _, tc := range []struct {
		name          string
		before, after map[string]Outcome
		want          []string
	}{
		{"both trials errored", map[string]Outcome{"r/one": failed}, map[string]Outcome{"r/one": failed}, []string{"Inconclusive: no scored before/after pairs", "installer TLS error"}},
		{"neither side ran", nil, nil, []string{"Inconclusive: no scored before/after pairs"}},
		{"disjoint scores", map[string]Outcome{"r/one": pass}, map[string]Outcome{"r/two": pass}, []string{"Inconclusive: no scored before/after pairs", "| 1/1 | 1/1 | – |"}},
		{"one of two pairs", map[string]Outcome{"r/one": pass, "r/two": failed}, map[string]Outcome{"r/one": pass, "r/two": {Scored: true}}, []string{"Inconclusive: no changes in the scored pairs", "| 1/1 | 1/2 | 0 |"}},
		{"all pairs unchanged", map[string]Outcome{"r/one": pass, "r/two": pass}, map[string]Outcome{"r/one": pass, "r/two": pass}, []string{"### dari-docs: No change in results", "2 of 2 before/after pairs were scored"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Report{Tasks: []string{"r/one", "r/two"}}
			if tc.before != nil || tc.after != nil {
				r.Rows = []Row{{Model: "test model", Harness: "pi", Before: tc.before, After: tc.after}}
			}
			got := r.Markdown(Context{Head: "abcdef012345"})
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("want %q in:\n%s", want, got)
				}
			}
		})
	}
}

func TestDocumentationReviewEligibility(t *testing.T) {
	for _, tc := range []struct {
		fields         string
		scored, passed bool
	}{
		{`"modelVerified":true,"apiCostUsd":0,"rewards":{"reward":1}`, true, true},
		{`"modelVerified":true,"apiCostUsd":0.5,"rewards":{"reward":0}`, true, false},
		{`"modelVerified":true,"apiCostUsd":0,"rewards":{"reward":1},"error":"provider error"`, false, false},
		{`"modelVerified":false,"apiCostUsd":0,"rewards":{"reward":1}`, false, false},
		{`"apiCostUsd":0,"rewards":{"reward":0}`, false, false},
		{`"modelVerified":true,"rewards":{"reward":1}`, false, false},
		{`"modelVerified":true,"apiCostUsd":-1,"rewards":{"reward":0}`, false, false},
		{`"modelVerified":true,"apiCostUsd":0,"rewards":{}`, false, false},
		{`"modelVerified":true,"apiCostUsd":0,"rewards":{"reward":null}`, false, false},
		{`"modelVerified":true,"apiCostUsd":0,"rewards":{"reward":1.1}`, false, false},
		{`"modelVerified":true,"apiCostUsd":0,"rubric":{"score":0.7,"passed":true},"rewards":{"reward":0}`, true, true},
		{`"cyberBlocked":true,"rewards":{"reward":0}`, true, false},
		{`"cyberBlocked":true,"rewards":{"reward":1}`, false, false},
		{`"cyberBlocked":true,"modelVerified":false,"rewards":{"reward":0}`, false, false},
	} {
		var trial selfbench.Trial
		if err := json.Unmarshal([]byte(`{"status":"completed",`+tc.fields+`}`), &trial); err != nil {
			t.Fatal(err)
		}
		got := outcome(trial, true)
		if got.Scored != tc.scored || got.Passed != tc.passed || (got.Error == "") != tc.scored {
			t.Errorf("%s: %+v", tc.fields, got)
		}
	}
}

func TestSettingsStaySeparateAndMissingScoresCannotRegress(t *testing.T) {
	var runs []selfbench.Evaluation
	if err := json.Unmarshal([]byte(`[
 {"id":"before","model":"a","modelLabel":"Shared","thinking":"high","trials":[{"runId":"r","taskId":"t","harness":"pi","status":"completed","modelVerified":true,"apiCostUsd":0,"rewards":{"reward":1}}]},
 {"id":"after","model":"a","modelLabel":"Shared","thinking":"high","trials":[{"runId":"r","taskId":"t","harness":"pi","status":"completed","modelVerified":true,"apiCostUsd":0,"rewards":{}}]},
 {"id":"after","model":"b","modelLabel":"Shared","thinking":"high","trials":[{"runId":"r","taskId":"t","harness":"pi","status":"completed","modelVerified":true,"apiCostUsd":0,"rewards":{"reward":0}}]},
 {"id":"after","model":"a","modelLabel":"Shared","thinking":"low","trials":[{"runId":"r","taskId":"t","harness":"pi","status":"completed","modelVerified":true,"apiCostUsd":0,"rewards":{"reward":0}}]},
 {"id":"failed","status":"failed","error":"sandbox unavailable"}]`), &runs); err != nil {
		t.Fatal(err)
	}
	r := Build([]selfbench.TaskRef{{RunID: "r", TaskID: "t"}}, runs, func(e selfbench.Evaluation) (Side, bool) {
		if e.ID == "before" {
			return Before, true
		}
		return After, true
	}, true)
	text := r.Markdown(Context{})
	if r.Regressed() || len(r.Rows) != 3 {
		t.Fatal(text)
	}
	for _, part := range []string{"Shared (high) [a]", "Shared (high) [b]", "Shared (low)", "no valid score", "sandbox unavailable", "Inconclusive"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q: %s", part, text)
		}
	}
}
