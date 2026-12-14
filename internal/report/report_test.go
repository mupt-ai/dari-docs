package report

import (
	"strings"
	"testing"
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
